.PHONY: help check fmt vet test proto-lint proto-gen py-lint py-test e2e load-test docker-up docker-down

GO_SERVICES := api-gateway user-service catalog-service order-service payment-service billing-service pkg

help: ## Show this help message
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

fmt: ## Format Go source code
	@echo "==> Formatting Go files..."
	@gofmt -w .

vet: ## Run Go static analysis (go vet)
	@echo "==> Running go vet across all services..."
	@for mod in $(GO_SERVICES); do (cd $$mod && go vet ./...) || exit 1; done

test: ## Run all unit tests with race detection
	@echo "==> Running Go unit tests across all services..."
	@for mod in $(GO_SERVICES); do (cd $$mod && go test -race ./...) || exit 1; done

proto-lint: ## Lint Protobuf schemas
	@echo "==> Linting Protobuf schemas..."
	@cd proto && buf lint

proto-gen: ## Generate Go code from Protobuf
	@echo "==> Generating Protobuf code..."
	@cd proto && buf generate

py-lint: ## Run Ruff linter on audio-worker
	@echo "==> Running Ruff on audio-worker..."
	@cd audio-worker && uvx ruff check .

py-test: ## Run Python unit tests on audio-worker
	@echo "==> Running Python unit tests on audio-worker..."
	@cd audio-worker && uv run --offline python -m unittest discover -s tests -v

e2e: ## Run full E2E smoke test against running Docker Compose stack
	@./scripts/e2e_test.sh

PEAK_READ_RPS ?= 1000
PEAK_ORDER_RPS ?= 200

load-test: ## Run k6 load test against api-gateway inside Docker network
	@docker run --rm -i --network soundwave-platform_backend-network grafana/k6 run -e BASE_URL=http://api-gateway:8080 -e PEAK_READ_RPS=$(PEAK_READ_RPS) -e PEAK_ORDER_RPS=$(PEAK_ORDER_RPS) - < loadtests/k6/load.js

check: fmt proto-lint vet test py-lint py-test ## Run all pre-push checks (fmt, lint, vet, test)
	@echo "==> [OK] All pre-push checks passed successfully!"

docker-up: ## Start local platform containers via Docker Compose
	@docker compose up -d

docker-down: ## Stop local platform containers
	@docker compose down
