VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE   ?= ghcr.io/caoergou/portico:dev

.PHONY: build test run validate docker up down helm-lint site

build:
	go build -ldflags "-X github.com/caoergou/portico/internal/gateway.Version=$(VERSION)" -o bin/portico ./cmd/portico

test:
	go vet ./... && go test ./...

# Run locally with the demo config; starts the mock MCP server too.
run: build
	@bin/portico mock-mcp -listen :9100 & \
	PORTICO_MOCK_MCP_URL=http://127.0.0.1:9100/mcp bin/portico serve -config examples/demo/portico.yaml; \
	kill %1 2>/dev/null || true

validate: build
	bin/portico validate -config examples/demo/portico.yaml

docker:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

up:
	docker compose up --build -d

down:
	docker compose down

helm-lint:
	helm lint deploy/helm/portico && helm template demo deploy/helm/portico >/dev/null

site:
	python3 scripts/gen_site.py .
