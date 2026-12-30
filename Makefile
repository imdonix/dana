SHELL := /bin/sh
.PHONY: web build test vet e2e helm-lint run clean

web:
	cd web && npm ci --no-audit --no-fund && npm run build

build: web
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/dana ./cmd/dana

test: web
	go test ./... -count=1

vet:
	go vet ./...

e2e: build
	cd e2e && npm ci --no-audit --no-fund
	cd e2e && node run.mjs

helm-lint:
	helm lint deploy/helm/dana
	helm template dana deploy/helm/dana > /dev/null

run: build
	@test -n "$$DANA_MASTER_KEY" || (echo "Set DANA_MASTER_KEY first (at least 32 characters, e.g. export DANA_MASTER_KEY=\$$(openssl rand -base64 48))" >&2; exit 1)
	./bin/dana

clean:
	rm -rf bin web/dist
