.PHONY: build unit integration services-up services-down

build:
	go build ./...

services-up:
	docker compose up -d --wait

services-down:
	docker compose down -v

unit:
	go test -v -count=1 ./internal/...

integration:
	go test -v -count=1 -tags=integration -parallel 1 ./test/integration/...

clean:
	go clean -testcache
