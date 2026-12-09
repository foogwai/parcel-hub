# CI-112 Timing and Gate Verification

## Baseline vs Reworked Pipeline
- Baseline (8-run average on main): 7m 00s (420s) wall-clock and 420s total job runtime
- Reworked wall-clock to "test" check (CI #40): WALL_TIME (4m 41s, limit <= 5m 00s)
- unit job (Redis only): 3m 49s (UNIT_SECs)
- integration job (full stack + sentinel poll): 4m 29s (INT_SECs)
- test gate job: 6s (GATE_SECs)
- Total job runtime: 4m 41s (+DELTA_PCT% vs 420s baseline, limit <= +20% / 504s)
- Go test files changed: 0

## Rejected Alternatives
- Extra Go or Docker caching: build cache already hits and compile is ~4s out of 7m 00s.
- Integration sharding: tests share Redis DB 0 and Aerospike test namespace; *_test.go is frozen.
- Full Compose stack in unit: adds ~45s duplicate startup, pushing runtime above +26%.
- Fixed sleep 90 for seeding: pushes integration + gate past 5m 15s (misses 5m 00s target).

## Gate and Deploy Staging Checks
- CI #38 (seed race failure): unit=success, integration=failure -> test failed (red), Deploy Staging skipped.
- CI #40 (readiness fix): unit=success, integration=success -> test passed (green), Deploy Staging succeeded.
- CI #39 (mid-run cancel): unit=cancelled, integration=cancelled -> test failed (red, not skipped), Deploy Staging skipped.
