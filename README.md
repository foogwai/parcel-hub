# parcel-hub

Carrier quote calculation, regional tariff lookup, and shipment booking service written in Go.

## Endpoints

- `GET /healthz` - service version and Redis connectivity probe
- `POST /v1/quotes` - dimensional-weight rate calculation backed by Aerospike regional hub tariffs and Redis quote caching
- `POST /v1/shipments` - idempotent shipment booking with Redis replay protection

## Local development

```bash
make services-up
make build
make unit
make integration
```

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `HTTP_ADDR` | `:8080` | HTTP listen address |
| `HTTP_READ_TIMEOUT` | `12s` | Request header read timeout |
| `REDIS_ADDR` | `127.0.0.1:6379` | Redis endpoint for quote cache and rate limits |
| `REDIS_DB` | `0` | Redis logical database index |
| `AEROSPIKE_HOST` | `127.0.0.1` | Aerospike host holding regional hub and tariff sets |
| `AEROSPIKE_PORT` | `3000` | Aerospike service port |
| `AEROSPIKE_NAMESPACE` | `test` | Aerospike namespace |
| `QUOTE_CACHE_TTL` | `5m` | Cached quote TTL |


## Notes

Integration tests expect local Redis and Aerospike containers from `docker-compose.yml`.
