# API Gateway (api-gw)

A production-style HTTP API gateway in Go. It sits in front of multiple backends and provides routing, load balancing, auth, rate limiting, caching, transforms, metrics, and hot reload.

## Features

- **Routing** — path (exact / prefix / `{param}`), method, header, and query matching with specificity ordering
- **Load balancing** — round-robin, smooth weighted RR (nginx-style), least-connections; skips unhealthy backends
- **Health checks** — active HTTP probes + passive ejection on consecutive upstream failures
- **Rate limiting** — Redis Lua token bucket with in-memory fallback (`fail_open`)
- **Auth** — JWT (HS256 / JWKS) and API key (SHA-256 hashed) plugins
- **Caching** — sharded in-memory LRU or Redis, TTL, `Cache-Control`, singleflight, admin purge
- **Transforms** — request/response headers, path, query, JSON body
- **Plugins** — compiled-in middleware registered by name, enabled per route from YAML
- **Observability** — JSON access logs (async channel), Prometheus metrics, `/healthz` `/readyz`
- **Lifecycle** — config hot reload (fsnotify + SIGHUP), graceful drain, SIGUSR2 listener-FD handoff for zero-downtime binary upgrades
- **HTTP/2** — TLS ALPN and optional plaintext h2c; pooled transports with tuned idle conns

## Quick start

```bash
# terminals: backends
go run ./examples/backend -name a -addr :9001 &
go run ./examples/backend -name b -addr :9002 &
go run ./examples/backend -name c -addr :9003 &

# gateway (Redis optional; set redis.enabled: false if none)
go run ./cmd/gateway -config configs/gateway.example.yaml
```

Or with Docker Compose:

```bash
docker compose up --build
curl -s http://127.0.0.1:8080/public/status
curl -s http://127.0.0.1:9090/metrics | head
```

## Architecture

```
Client → Listener (HTTP/1.1, HTTP/2, h2c)
       → Recovery + Request ID + concurrency limit
       → Router (path / header / query)
       → Per-route plugin chain (auth → ratelimit → cache → transform → …)
       → Load balancer → ReverseProxy (pooled Transport) → backends
```

Config versions are compiled into an immutable `Snapshot` and swapped with `atomic.Pointer`, so in-flight requests keep their old route table.

## Config reference

See [`configs/gateway.example.yaml`](configs/gateway.example.yaml). Top-level keys:

| Key | Purpose |
|-----|---------|
| `server` | listen addr, timeouts, h2c, max concurrency, drain/shutdown |
| `admin` | metrics/health/purge listener (default `:9090`) |
| `redis` | optional Redis for rate limit + cache |
| `plugins` | global middleware applied to every route |
| `upstreams` | named backend pools + strategy + health + proxy settings |
| `routes` | match rules, upstream name, strip_prefix, per-route plugins |

### Plugin names

`auth_jwt`, `auth_apikey`, `ratelimit`, `cache`, `transform`, `cors`, `requestlog`

### Admin API

- `GET /healthz` — liveness
- `GET /readyz` — readiness (false during drain)
- `GET /metrics` — Prometheus
- `POST /cache/purge` — body `{"key":"..."}` or `{"prefix":"..."}`

## Hot reload and upgrades

- Edit the YAML or send `SIGHUP` — routes rebuild and swap atomically.
- `SIGTERM` / `SIGINT` — mark not ready, wait `drain_delay`, then `Shutdown`.
- `SIGUSR2` — spawn a child with inherited listen FDs (`GATEWAY_UPGRADE=1`), then drain the parent (zero-downtime binary replace).

## Development

```bash
make test          # unit + integration
make race          # go test -race ./...
make bench         # router/balancer benchmarks
make build         # bin/gateway, bin/backend
```

## Load testing

```bash
# start gateway + backends, then:
chmod +x scripts/load.sh
./scripts/load.sh http://127.0.0.1:8080/public/status
```

Typical local results on a laptop (illustrative): multi-thousand RPS with p99 under tens of ms for a simple echo path; use `make race` and your own `hey`/`vegeta` runs for numbers on your hardware.

## Layout

```
cmd/gateway/           main wiring
internal/config/       YAML schema, validation, watcher
internal/router/       matchers
internal/balancer/     RR / weighted / least_conn
internal/health/       active + passive checks
internal/proxy/        ReverseProxy + pooling + retries
internal/plugin/       registry + chain
internal/plugins/*     built-in plugins
internal/auth/         JWT + API keys
internal/ratelimit/    Redis + local token bucket
internal/cache/        memory LRU + Redis
internal/transform/    request/response mutations
internal/observability/ logs + metrics
internal/runtime/      snapshot build + atomic swap
internal/server/       listeners, admin, upgrade
examples/backend/      echo service for demos
```
