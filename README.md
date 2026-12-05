<div align="center">

# soundwave-platform

**Event-Driven Music Streaming & Monetization Microservices**

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Python](https://img.shields.io/badge/Python-3.13-3776AB?logo=python&logoColor=white)
![gRPC](https://img.shields.io/badge/gRPC-Protobuf%20%2F%20buf-244C5A?logo=grpc&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-7-DC382D?logo=redis&logoColor=white)
![RabbitMQ](https://img.shields.io/badge/RabbitMQ-3-FF6600?logo=rabbitmq&logoColor=white)
![MinIO](https://img.shields.io/badge/MinIO-S3-C72E49?logo=minio&logoColor=white)
![Docker](https://img.shields.io/badge/Docker%20Compose-2496ED?logo=docker&logoColor=white)
![Prometheus](https://img.shields.io/badge/Prometheus-E6522C?logo=prometheus&logoColor=white)
![Grafana](https://img.shields.io/badge/Grafana-F46800?logo=grafana&logoColor=white)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-Tempo%20%2B%20Loki-425CC7?logo=opentelemetry&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-yellow)

</div>

---

<p align="center">
  <img src="docs/architecture.png" alt="soundwave-platform architecture">
</p>

<p align="center">
  <sub>Interactive topology map with zoom, pan & dependency highlighting: <a href="docs/architecture.html"><code>docs/architecture.html</code></a></sub>
</p>

---

## | Highlights

- **Orchestrated Saga Pattern** — `order-service` orchestrates fulfillment (`PayOrder` → `catalog.grant_entitlements` → `billing.settle_order` → `Paid`) with automatic compensating actions (`catalog.revoke_entitlements`, `payment.refund`) and `SagaJanitor` handling step timeouts & retries
- **Transactional Outbox + Inbox** — atomic DB state transitions + outbox events in `order-service`, `catalog-service`, `payment-service`, and `billing-service`, paired with `ProcessedCommands` inbox deduplication and RabbitMQ DLX/DLQ
- **Contract-First gRPC** — Protobuf schemas linted and generated via `buf` (`proto/` → `gen/go/`), powering internal communication behind `api-gateway`
- **Async Media Pipeline** — presigned MinIO S3 uploads trigger `tracks.raw.uploaded` AMQP events consumed by `audio-worker` (Python 3.13 + FFmpeg/FFprobe) to produce 320kbps MP3s, 30s previews, and extracted cover art
- **Double-Entry Ledger & Multi-Currency FX** — `billing-service` maintains immutable balanced ledger entries, splits platform fee (15%) and artist share (85%), and caches OpenER FX rates in Redis
- **Uzbekistan Payment Gateways (Payme & Click)** — `payment-service` supports `UZS` checkout sessions and callbacks for **Payme** (JSON-RPC 2.0 Merchant API) and **Click** (Shop API `prepare`/`complete` + optional OFD fiscalization) alongside the `mock` gateway
- **Full Observability Stack** — unified `pkg/logger` (`slog` JSON with `request_id`, `trace_id`, `span_id`), Prometheus `:9090/metrics` + `/healthz` across all 7 services, Promtail + Loki logs, OpenTelemetry + Grafana Tempo distributed tracing, and a pre-provisioned Grafana dashboard

---

## | Services & Ports

| Service | Language | Public / RPC Port | Observability Port | Responsibility |
| --- | --- | --- | --- | --- |
| `nginx` | Nginx | `:80` (HTTP) | `:80/nginx_status` | Reverse proxy, rate limiting, `X-Request-ID`, JSON logs |
| `api-gateway` | Go | `:8080` (internal HTTP) | `:9090` (internal) | Edge routing, JWT validation, `x-request-id`, `otelhttp` |
| `user-service` | Go | `:50051` (gRPC) | `:9090` (internal) | Registration, login, JWT rotation, Redis user cache |
| `catalog-service` | Go | `:50052` (gRPC) | `:9090` (internal) | Artists, albums, tracks, playlists, MinIO URLs, entitlements |
| `billing-service` | Go | `:50053` (gRPC health) | `:9090` (internal) | Wallets, double-entry ledger, payouts, FX conversion |
| `order-service` | Go | `:50054` (gRPC) | `:9090` (internal) | Orders, Saga orchestrator, `SagaJanitor`, outbox relay |
| `payment-service` | Go | `:50055` (gRPC), `:8085` (internal HTTP) | `:9090` (internal) | Payment sessions (`mock`, `payme`, `click`), PSP callbacks/webhooks, OFD receipts, idempotent refunds |
| `audio-worker` | Python | — (AMQP consumer) | `:9090` (internal) | FFmpeg transcoding, 30s preview, cover art extraction |

---

<details>
<summary><b>Saga &amp; Event Flow</b></summary>

<br>

**1. Order Creation & Payment**
1. Client sends `POST /api/v1/orders` via `nginx` → `api-gateway` → `order-service` (`CreateOrder`). `order-service` fetches live track/album prices from `catalog-service` over gRPC and persists the order in `pending_payment` state.
2. Client initiates a payment session via `payment-service`. When the payment provider confirms payment via webhook (`POST /webhooks/{provider}`), `payment-service` atomically marks the payment as succeeded and records a `payment.succeeded` event in its transactional outbox.

**2. Saga Fulfillment (`order-service` Orchestrator)**
1. `order-service` consumes `payment.succeeded`, transitions the order to `processing`, and publishes `catalog.grant_entitlements` to RabbitMQ via its outbox.
2. `catalog-service` idempotently grants track/album ownership (`user_purchases` + inbox deduplication) and replies with `saga.reply.catalog.entitlements_granted`.
3. `order-service` then publishes `billing.settle_order`. `billing-service` splits the revenue (85% artist wallet, 15% platform fee), writes immutable double-entry ledger rows, and replies with `saga.reply.billing.settled`.
4. `order-service` transitions the order to `paid`.

**3. Compensations & Timeout Recovery**
- **Catalog grant fails:** `order-service` publishes `payment.refund` → `payment-service` refunds the payment and marks the order `failed`.
- **Billing settlement fails:** `order-service` publishes `catalog.revoke_entitlements` to `catalog-service` and `payment.refund` to `payment-service` in reverse order.
- **Step timeout / lost message:** `SagaJanitor` periodically scans stuck `processing` orders past their step deadline, retries the step up to `SAGA_MAX_STEP_RETRIES`, or triggers compensation automatically.

</details>

---

## | Getting Started

**Clone the repository:**
```bash
git clone https://github.com/Lama189/soundwave-platform.git
cd soundwave-platform
```

---

<details>
<summary><b>Option 1: Docker Compose (recommended)</b></summary>

<br>

### Option 1: Docker Compose (recommended)

**1. Configure environment variables:**

```bash
cp .env.example .env
```

**2. Build and start the entire platform:**

```bash
docker compose up --build -d
```

**If building all 7 services at once is heavy on CPU/RAM**, bring up infrastructure first and build services one by one:

```bash
# 1. Infrastructure & Observability
docker compose up -d postgres redis rabbitmq minio prometheus loki promtail tempo grafana

# 2. Build services
docker compose build user-service catalog-service order-service payment-service billing-service api-gateway audio-worker

# 3. Start application services
docker compose up -d
```

**Endpoints:**
- API Gateway (via Nginx): `http://localhost/api/v1/...`
- Payment Webhooks (via Nginx): `http://localhost/webhooks/{provider}` (`payme`, `click/prepare`, `click/complete`, `mock`)
- Grafana (Overview, Loki, Tempo, Prometheus): `http://localhost:3000` (`admin` / `admin` or `GRAFANA_ADMIN_*` from `.env`)
- Prometheus: `http://localhost:9090`
- Tempo: `http://localhost:3200` (OTLP gRPC `:4317`, HTTP `:4318`)
- RabbitMQ Management UI: `http://localhost:15672`
- MinIO Console: `http://localhost:9001`

**Shut down:**

```bash
docker compose down
```

</details>

---

<details>
<summary><b>Option 2: Local Checks &amp; Tooling</b></summary>

<br>

### Option 2: Local Checks &amp; Tooling

Run formatting, Protobuf linting, `go vet`, all Go unit tests (`-race`), and Ruff linting on `audio-worker`:

```bash
make check
```

Useful Makefile targets:

```bash
make proto-lint   # Lint Protobuf schemas with buf
make proto-gen    # Regenerate Go gRPC stubs
make vet          # Run go vet across all Go modules
make test         # Run unit tests with -race across all Go modules
make py-lint      # Run Ruff linter on audio-worker
```

</details>
