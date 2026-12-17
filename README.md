# Courier

[![CI](https://github.com/ChumelRamirez/courier-deploy/actions/workflows/ci.yml/badge.svg)](https://github.com/ChumelRamirez/courier-deploy/actions/workflows/ci.yml)

**Courier is a real-time messaging system built from Go microservices with an Angular web app.** Browsers talk REST and WebSockets to an API gateway; the gateway talks gRPC to the user, chat and notifications services; chat events flow through RabbitMQ; Redis carries live fan-out, presence, rate limits and token revocation. This repo is the hub: architecture, Docker Compose, a Helm chart for kind, and an end-to-end test suite that CI runs against both.

![Courier web app](docs/screenshot.png)

| Repo | What it is |
| --- | --- |
| **courier-deploy** (this) | Compose, Helm chart, kind scripts, end-to-end tests, architecture |
| [courier-proto](https://github.com/ChumelRamirez/courier-proto) | gRPC + event contracts (buf lint, breaking-change checks) |
| [courier-web](https://github.com/ChumelRamirez/courier-web) | Angular web app: responsive, optimistic sends, self-healing WebSocket |
| [courier-gateway](https://github.com/ChumelRamirez/courier-gateway) | REST + WebSocket edge, JWT auth, Redis fan-out, rate limiting, demo client |
| [courier-user](https://github.com/ChumelRamirez/courier-user) | Accounts, bcrypt, JWT issuing |
| [courier-chat](https://github.com/ChumelRamirez/courier-chat) | Rooms, messages, idempotent sends, event publishing |
| [courier-notifications](https://github.com/ChumelRamirez/courier-notifications) | RabbitMQ consumer, retries + dead-lettering, inbox API |

## Architecture

```mermaid
flowchart LR
    B[Browser] -- "app bundle" --> W[web<br/>Angular + nginx]
    B -- "REST + WebSocket" --> G1[gateway pod 1]
    B -- "REST + WebSocket" --> G2[gateway pod 2]
    G1 & G2 -- gRPC --> U[user]
    G1 & G2 -- gRPC --> C[chat]
    G1 & G2 -- gRPC --> N[notifications]
    U --> MU[(MongoDB<br/>courier_user)]
    C --> MC[(MongoDB<br/>courier_chat)]
    N --> MN[(MongoDB<br/>courier_notifications)]
    C -- "publish MessageSent<br/>(confirmed, persistent)" --> X{{RabbitMQ<br/>courier.events}}
    X -- chat.message.sent --> Q[[notifications.message-sent<br/>quorum queue]]
    Q --> N
    Q -. "after 5 failed deliveries" .-> DLQ[[dead-letter queue]]
    N -- gRPC BatchGetUsers --> U
    C -- "PUBLISH courier:user:&lt;id&gt;" --> R[(Redis)]
    N -- "PUBLISH courier:user:&lt;id&gt;" --> R
    R -- "SUBSCRIBE (per connected user)" --> G1 & G2
```

Each service owns its own database (here, separate MongoDB databases on one server). Nobody reads another service's data directly; they ask over gRPC or react to events.

### Sending a message

```mermaid
sequenceDiagram
    participant A as ana (browser)
    participant G as gateway
    participant C as chat
    participant R as Redis
    participant Q as RabbitMQ
    participant N as notifications
    participant B as bob (browser, other gateway pod)

    A->>G: WS {"type":"send", room_id, body:"hi @bob", client_msg_id}
    G->>G: rate limit (Redis, per user)
    G->>C: SendMessage (gRPC)
    C->>C: check membership, parse @mentions, insert (unique client_msg_id)
    C->>R: PUBLISH courier:user:<each member>
    R-->>B: (bob's gateway pod is subscribed) {"type":"message"}
    C->>Q: MessageSent (protobuf, waits for broker confirm)
    C-->>G: message
    G-->>A: {"type":"ack", data: message}
    Q->>N: deliver
    N->>N: resolve @mentions (user svc), check presence (Redis)
    N->>N: insert notification (unique user+message)
    N->>R: PUBLISH {"type":"notification"} to online mentioned users
    N-->>Q: ack
```

### Design decisions

| Decision | Why |
| --- | --- |
| **gRPC between services, REST/WS at the edge** | Typed contracts and codegen inside; browser-friendly protocols outside. The gateway is the only public surface. |
| **Redis pub/sub for live delivery** | Any gateway replica can hold a user's socket. Each replica subscribes only to the channels of users connected to it, so fan-out scales with connections, not with the number of pods. |
| **RabbitMQ for notifications** | Notifications must not be lost when a consumer is down, unlike live delivery. Publisher confirms + persistent messages + quorum queues give durability; manual acks give at-least-once processing. |
| **Retry and dead-lettering** | Transient failures are requeued after a backoff; the quorum queue's `x-delivery-limit` moves a message to `notifications.message-sent.dlq` after 5 tries, and undecodable messages go there immediately. Nothing loops forever. |
| **Idempotency everywhere** | Clients send `client_msg_id`; a retry returns the stored message instead of a duplicate. Notifications have a unique `(user_id, message_id)` index, so redeliveries are harmless. |
| **Store first, then publish** | If RabbitMQ is down, `SendMessage` returns `503` after saving; the client retries with the same `client_msg_id`, which republishes. (A transactional outbox would remove the retry requirement; see *Next steps*.) |
| **Stateless JWT auth + Redis denylist** | The gateway verifies tokens locally (no call per request). Logout writes the token id to Redis with a TTL equal to the token's remaining lifetime. |
| **Presence with TTL heartbeats** | `courier:presence:<user>` is a hash with one field per socket and a 60 s TTL, refreshed every 20 s. A crashed pod can't leave users "online" forever. |
| **Web app as its own deployable** | courier-web is a static Angular bundle on nginx that proxies `/api` and `/ws` to the gateway, so the browser stays same-origin (no CORS, no extra WebSocket origin rules). It scales and ships independently of the Go services. |
| **Distributed tracing** | OpenTelemetry spans propagate over gRPC *and* through RabbitMQ message headers, so one trace shows gateway → chat → RabbitMQ → notifications → user. |

## Run it

### Docker Compose (quickest)

```sh
git clone https://github.com/ChumelRamirez/courier-deploy && cd courier-deploy
cp .env.example .env            # set JWT_SECRET (openssl rand -hex 32)
docker compose up -d --wait
```

| URL | What |
| --- | --- |
| http://localhost:3000 | Courier web app (open two browsers, or a phone-sized window, and register two users) |
| http://localhost:8080 | Gateway: REST/WebSocket API, plus its small built-in demo client |
| http://localhost:15672 | RabbitMQ management (courier / courier): queues, DLQ, message rates |
| http://localhost:16686 | Jaeger: traces across all four services |

To build from source instead of pulling images, clone the service repos next to this one and run `docker compose -f compose.yaml -f compose.build.yaml up -d --build --wait`.

### Kubernetes on kind (Helm)

```sh
scripts/kind-up.sh                  # Linux / macOS / WSL
.\scripts\kind-up.ps1               # Windows PowerShell
.\scripts\kind-up.ps1 -Cluster dev  # reuse an existing cluster, then port-forward
```

The script creates a `courier` kind cluster (web app on http://localhost:3000, gateway on http://localhost:8080), loads the images, and installs the chart with **two gateway replicas**, two web, two chat and two notifications pods, MongoDB, Redis and RabbitMQ. Add `-Source local` / `SOURCE=local` to build from sibling checkouts. The chart uses Kubernetes-native gRPC health probes, non-root read-only containers, a PodDisruptionBudget for the gateway, and a WebSocket-friendly ingress when `ingress.enabled=true` (`/api` and `/ws` to the gateway, everything else to the web app). An existing cluster created without this repo's `kind-config.yaml` has no port 3000 mapping: use `kubectl port-forward svc/courier-web 3000:8080`.

```sh
kubectl get pods -l app.kubernetes.io/instance=courier
kubectl port-forward svc/courier-rabbitmq 15672:15672
helm uninstall courier   # or scripts/kind-down.sh
```

## End-to-end tests

[`e2e/`](e2e/e2e_test.go) registers four users and drives the public API the way the browser does: create a private room, open WebSockets, send with a mention, receive it live on another socket, receive the mention notification, check that an offline member gets an inbox entry from the queue consumer, retry a send idempotently, check access control and logout revocation. [`web_test.go`](e2e/web_test.go) checks that the web app serves its routes and proxies REST and the WebSocket to the gateway.

```sh
cd e2e && COURIER_URL=http://localhost:8080 COURIER_WEB_URL=http://localhost:3000 go test -v ./...
```

CI runs the suite on every push, on PRs and nightly, against **both** Docker Compose and the Helm chart on a kind cluster, building every service from its latest `main`.

## API

All routes are under `/api/v1` and take `Authorization: Bearer <token>` except register and login.

| Method | Path | |
| --- | --- | --- |
| POST | `/auth/register` | `{username, email, password, display_name?}` → user + token |
| POST | `/auth/login` | `{login, password}` → user + token |
| POST | `/auth/logout` | revoke the current token |
| GET | `/me` | current user |
| GET | `/users?ids=a,b` | public profiles |
| GET | `/rooms?include_public=true` | rooms you're in (plus public ones) |
| POST | `/rooms` | `{name, members: [usernames], is_private}` |
| POST | `/rooms/{id}/join` | join a public room |
| GET | `/rooms/{id}/messages?before=<id>&limit=50` | history, newest first |
| POST | `/rooms/{id}/messages` | `{body, client_msg_id}`: REST alternative to the WebSocket |
| GET | `/notifications?unread=true` | inbox |
| GET | `/notifications/unread-count` | badge count |
| POST | `/notifications/read` | `{ids: [...]}` or `{all: true}` |

WebSocket: `GET /ws?token=<token>`. Send `{"type":"send","room_id","body","client_msg_id"}` or `{"type":"ping"}`; receive `message`, `notification`, `ack`, `pong` and `error` frames.

## Next steps

- Transactional outbox in chat so a send never needs a client retry.
- Read receipts and typing indicators (Redis, ephemeral).
- Prometheus metrics and a Grafana dashboard next to the traces.
- Horizontal Pod Autoscaler on gateway CPU and open sockets.

## License

MIT
