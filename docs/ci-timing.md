# CI-112 timing and gate verification

## Baseline vs Reworked Pipelin
- Baseone (8-run average on main): 7m 00s wall-clock and 420s total job runtime
- Reworked wall-clock to "test" check (RUN #30): 4m 39s (limit <= 5m 00s)
- unit job(Redis only): 4m 36s
- integraion job ( full stack + sentinel poll): 4m 31s
- test gate job: 2s
- Total job runtime: 4m 39s (limit <= +20% / 504s)
- Go test files changed: 0

## Rejected alternatives
- Extra go or Docker caching: build cache already hits and compile is ~4s out of 7m 00s.
- Integration sharding: tests share Redis DB 0 and Aerospike test namespace; *_test.go is frozen.
- Full Compoose stack in unit: adds ~45s duplicate startup, pushing runtime above +26%
- Fixed sleep 90 for seeding: pushes integration + gate past 5m 15s (misses 5m 00s target).

## Gate and Deploy Staging Checks
- CI #28 (seed race failure): unit=success, integration=failure -> test failed (red), Deploy Staging skipped.
- CI #30 (readiness fix): unit=success, integration=success -> test passed (green), Deploy Staging succeeded.
- CI #31 (mid-run cancel): unit=cancelled, integration=cancelled -> test failed(red, not skipped), Deploy Staging skipped. 
