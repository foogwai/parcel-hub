#!/usr/bin/env bash
set -euo pipefail

AEROSPIKE_HOST="${AEROSPIKE_HOST:-aerospike}"
AEROSPIKE_PORT="${AEROSPIKE_PORT:-3000}"

echo "[seed] waiting for aerospike cluster & namespace at ${AEROSPIKE_HOST}:${AEROSPIKE_PORT}..."
for i in $(seq 1 45); do
  if aql -h "${AEROSPIKE_HOST}" -p "${AEROSPIKE_PORT}" -c "SHOW SETS" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

# Regional hub catalog: prefix|hub_code|region|carrier|default_zone|base_cents|per_kg_cents|fuel_bps|res_cents
HUBS=(
  "941|HUB-SFO|US-WEST|WESTEX|2|780|185|850|310"
  "900|HUB-LAX|US-WEST|WESTEX|2|760|180|850|305"
  "981|HUB-SEA|US-WEST|WESTEX|3|810|195|875|325"
  "802|HUB-DEN|US-MTN|MIDCARGO|2|790|190|860|315"
  "606|HUB-ORD|US-MID|MIDCARGO|2|750|175|830|295"
  "752|HUB-DFW|US-SOUTH|MIDCARGO|2|740|170|825|290"
  "303|HUB-ATL|US-SOUTH|EASTAIR|2|770|180|840|300"
  "100|HUB-JFK|US-EAST|EASTAIR|1|830|205|890|350"
  "021|HUB-BOS|US-EAST|EASTAIR|2|820|200|880|340"
  "191|HUB-PHL|US-EAST|EASTAIR|1|795|188|860|320"
  "331|HUB-MIA|US-SOUTH|EASTAIR|3|845|210|900|345"
  "850|HUB-PHX|US-WEST|WESTEX|2|775|182|845|305"
)

batch=0
for entry in "${HUBS[@]}"; do
  batch=$((batch + 1))
  IFS='|' read -r prefix hub_code region carrier def_zone base per_kg fuel res <<< "${entry}"

  aql -h "${AEROSPIKE_HOST}" -p "${AEROSPIKE_PORT}" -c \
    "INSERT INTO test.hubs (PK, hub_code, region, carrier, zone, routes) VALUES ('${prefix}', '${hub_code}', '${region}', '${carrier}', ${def_zone}, 4)" >/dev/null

  for z in 1 2 3 4; do
    z_base=$((base + (z - 1) * 110))
    z_kg=$((per_kg + (z - 1) * 28))
    z_fuel=$((fuel + (z - 1) * 35))
    lane_id="${hub_code}-Z${z}"
    aql -h "${AEROSPIKE_HOST}" -p "${AEROSPIKE_PORT}" -c \
      "INSERT INTO test.tariffs (PK, carrier, zone, base_cents, per_kg_cents, fuel_bps, res_cents) VALUES ('${lane_id}', '${carrier}', ${z}, ${z_base}, ${z_kg}, ${z_fuel}, ${res})" >/dev/null
  done

  echo "[seed] loaded batch ${batch}/12 (${hub_code} tariffs Z1..Z4)"
  sleep 4
done

aql -h "${AEROSPIKE_HOST}" -p "${AEROSPIKE_PORT}" -c \
  "INSERT INTO test.seed_ready (PK, status, hubs, lanes) VALUES ('ready', 'COMPLETE', 12, 48)" >/dev/null

echo "[seed] complete: 12 hubs and 48 tariff lanes ready."
