#!/usr/bin/env bash
set -euo pipefail

mkdir -p /opt/parcel-hub/geodata
echo "Building regional postal prefix routing index (12 hubs, 999 prefixes)..."
for shard in $(seq 1 18); do
  for p in $(seq 1 55); do
    idx=$(( (shard - 1) * 55 + p ))
    printf "%03d,ZONE-%d,BATCH-%02d\n" "$idx" "$(( (idx % 4) + 1 ))" "$shard" >> /opt/parcel-hub/geodata/prefixes.csv
  done
  sleep 2
done
echo "Compiled $(wc -l < /opt/parcel-hub/geodata/prefixes.csv) postal routing entries."
