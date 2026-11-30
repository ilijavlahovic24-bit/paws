.PHONY: help up down logs test lint proto

help:
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-10s %s\n", $$1, $$2}'

up:
	docker compose up -d

down:
	docker compose down

logs:
	docker compose logs -f

test:
	@for m in services/ingestion services/aggregator services/control-plane libs tools/loadgen tools/exporter; do \
		(cd $$m && go test ./...) || exit 1; \
	done

lint: 
	@test -z "$$(gofmt -l .)" || (echo "gofmt: neformatirani fajlovi"; gofmt -l .; exit 1)

proto:
	buf generate