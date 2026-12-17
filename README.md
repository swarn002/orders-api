# Orders API

A small multi-organisation order-tracking REST API written in Go. It covers authentication, role-based access, customers, orders with server-computed totals, a guarded status workflow, pagination and filtering, strict organisation isolation, an audit trail and failed-login throttling.

**Stack:** Go 1.26, [`chi`](https://github.com/go-chi/chi) router, [`pgx/v5`](https://github.com/jackc/pgx) + `pgxpool`, PostgreSQL 16/17, bcrypt password hashes, opaque Bearer session tokens. No ORM.

---

## Quick start (Docker Compose)

Requirements: Docker Engine with Compose v2.

```bash
cp .env.example .env          # optional: Compose already has local defaults
docker compose up --build -d  # starts PostgreSQL + API; API applies migrations on startup
docker compose exec api /app/seed
curl http://localhost:8080/healthz
```

`docker compose up` starts two services:

- `db` — PostgreSQL 17 on host port `5433` (container port `5432`, so it does not clash with a local PostgreSQL). Data lives in the `postgres_data` volume.
- `api` — the API on [http://localhost:8080](http://localhost:8080), built from the multi-stage `Dockerfile` and run as a non-root user. It waits for the database health check and applies embedded migrations before listening.

The seed command is separate from `up` on purpose: it is safe to run repeatedly, but you should decide when demo data appears in a database. It prints the demo accounts and does not print the password.

```bash
docker compose exec api /app/seed   # idempotent seed
docker compose down                # stop containers, keep the database volume
docker compose down -v             # stop containers and delete the database volume
```

### Seeded demo accounts

All four accounts use the password from `SEED_PASSWORD` (default in Compose: `orders-demo-pass`).

| Organisation | Role | Email |
| --- | --- | --- |
| Northwind Traders | admin | `admin@northwind.test` |
| Northwind Traders | viewer | `viewer@northwind.test` |
| Acme Supplies | admin | `admin@acme.test` |
| Acme Supplies | viewer | `viewer@acme.test` |

The seed also adds 6 customers (3 per organisation) and 9 orders (5 for Northwind, 4 for Acme) spread across `pending`, `confirmed`, `shipped`, `delivered` and `cancelled`, with line items and matching audit history.

> The Compose credentials and demo password are local development defaults, not secrets. Override them in `.env` for anything shared. If you change `POSTGRES_DB`, `POSTGRES_USER` or `POSTGRES_PASSWORD`, also set `DATABASE_URL` in `.env` to the matching URL-encoded address inside the Compose network, for example `postgres://orders:orders@db:5432/orders?sslmode=disable`.

---

## Running locally without Docker

Requirements: Go 1.26+ and a reachable PostgreSQL 16+ database.

```bash
createdb orders_api
export DATABASE_URL='postgres://localhost:5432/orders_api?sslmode=disable'
export SEED_PASSWORD='orders-demo-pass'

go run ./cmd/seed   # applies migrations, inserts demo data
go run ./cmd/api    # applies migrations, listens on :8080
```

`make` wraps the common commands. Its defaults assume the Compose PostgreSQL is running on `localhost:5433` and a local PostgreSQL on `localhost:5432` is available for tests.

```bash
make run          # go run ./cmd/api against DATABASE_URL
make seed         # go run ./cmd/seed with SEED_PASSWORD
make test         # go test ./... against TEST_DATABASE_URL
make test-race    # go test -race ./...
make build        # binaries in bin/api and bin/seed
make docker-up    # docker compose up --build -d
make docker-seed  # docker compose exec api /app/seed
make docker-down  # docker compose down -v
```

---

## Configuration

| Variable | Used by | Default | Notes |
| --- | --- | --- | --- |
| `DATABASE_URL` | API, seed | — (required) | PostgreSQL connection string, e.g. `postgres://orders:orders@db:5432/orders?sslmode=disable` |
| `PORT` | API | `8080` | Listen port |
| `SESSION_TTL` | API | `24h` | Go duration; lifetime of a session token |
| `LOGIN_MAX_ATTEMPTS` | API | `5` | Failed logins allowed per key per window |
| `LOGIN_WINDOW` | API | `15m` | Go duration; fixed rate-limit window |
| `SEED_PASSWORD` | seed | — (required) | Password assigned to all demo users; 8–72 bytes |

Compose-only variables in `.env.example`: `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_PORT` (host side, default `5433`), `API_PORT` (default `8080`).

---

## Authentication and roles

- `POST /api/v1/auth/login` exchanges email + password for an opaque random token. Send it as `Authorization: Bearer <token>`.
- Only the SHA-256 hash of a token is stored in `sessions`. Tokens cannot be recovered from the database.
- Sessions expire after `SESSION_TTL`; expired sessions are rejected and opportunistically deleted on successful logins.
- `POST /api/v1/auth/logout` revokes the current session. Multiple concurrent sessions per user are allowed.
- Passwords are bcrypt hashes. Login uses a dummy bcrypt comparison for unknown emails so those requests take comparable time.
- After `LOGIN_MAX_ATTEMPTS` failed logins for the same **client IP + email** within `LOGIN_WINDOW`, further attempts get `429` with a `Retry-After` header until the window expires. A successful login clears the counter. Other accounts from the same IP are unaffected.
- Rate-limit state is in memory, per API instance, and resets on restart. The API does not trust `X-Forwarded-For`; behind a reverse proxy, terminate rate limiting at the edge or add trusted-proxy handling.

### Role matrix

| Capability | viewer | admin |
| --- | --- | --- |
| Read customers, orders and order audit logs in own organisation | Yes | Yes |
| Create, update or delete customers | No (`403`) | Yes |
| Create orders | No (`403`) | Yes |
| Change order status | No (`403`) | Yes, when the transition is valid |

Every mutation is guarded by `requireAdmin` middleware before the handler runs. Role checks on status changes are also enforced inside the locked database transaction, so the rule is data-driven rather than relying only on routing.

---

## API reference

Base path: `/api/v1`. Request and response bodies are JSON. Unknown JSON fields, multiple JSON values, malformed JSON and bodies over 1 MiB are rejected.

### Error format

All errors use one envelope:

```json
{
  "error": {
    "code": "invalid_transition",
    "message": "Cannot move order from pending to shipped.",
    "details": {
      "current_status": "pending",
      "requested_status": "shipped",
      "allowed_next": ["confirmed", "cancelled"]
    },
    "request_id": "hostname/abc123-000004"
  }
}
```

`details` is omitted when it adds nothing. `request_id` matches the API's structured request logs.

| HTTP | Codes |
| --- | --- |
| 400 | `validation_error`, `invalid_json`, `invalid_id`, `invalid_pagination`, `invalid_status` |
| 401 | `unauthorized` (no/invalid header shape), `invalid_token` (unknown/expired/revoked token), `invalid_credentials` |
| 403 | `forbidden` |
| 404 | `not_found`, `customer_not_found`, `route_not_found` |
| 405 | `method_not_allowed` |
| 409 | `invalid_transition`, `customer_email_exists`, `customer_in_use` |
| 413 | `payload_too_large` |
| 429 | `too_many_attempts` |
| 500 | `internal_error` |
| 503 | `unavailable` |

### Endpoints

| Method | Path | Access | Description |
| --- | --- | --- | --- |
| `GET` | `/healthz` | public | Pings PostgreSQL; `200` or `503` |
| `POST` | `/api/v1/auth/login` | public | Log in and create a session |
| `GET` | `/api/v1/auth/me` | viewer, admin | Current user and organisation |
| `POST` | `/api/v1/auth/logout` | viewer, admin | Revoke current session (`204`) |
| `GET` | `/api/v1/customers` | viewer, admin | Paginated customer list (`page`, `per_page`) |
| `POST` | `/api/v1/customers` | admin | Create a customer (`201`, `Location` header) |
| `GET` | `/api/v1/customers/{customerID}` | viewer, admin | Get one customer |
| `PATCH` | `/api/v1/customers/{customerID}` | admin | Partially update `name` and/or `email` |
| `DELETE` | `/api/v1/customers/{customerID}` | admin | Delete an unused customer (`204`; `409` if it has orders) |
| `GET` | `/api/v1/orders` | viewer, admin | Paginated order list; optional `status` filter |
| `POST` | `/api/v1/orders` | admin | Create a pending order (`201`, `Location` header) |
| `GET` | `/api/v1/orders/{orderID}` | viewer, admin | Get one order with customer and line items |
| `PATCH` | `/api/v1/orders/{orderID}/status` | admin | Request a status transition |
| `GET` | `/api/v1/orders/{orderID}/audit-logs` | viewer, admin | Creation and status-change history for an order |

### Login

```bash
curl -s -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@northwind.test","password":"orders-demo-pass"}'
```

```json
{
  "token": "<43-character opaque token>",
  "token_type": "Bearer",
  "expires_at": "2026-12-18T08:00:00Z",
  "user": {
    "id": "aaaaaaaa-0000-4000-8000-000000000001",
    "email": "admin@northwind.test",
    "full_name": "Priya Nair",
    "role": "admin",
    "organization": {
      "id": "11111111-1111-4111-8111-111111111111",
      "name": "Northwind Traders",
      "slug": "northwind-traders"
    }
  }
}
```

The same user object is returned by `GET /api/v1/auth/me`.

```bash
TOKEN='<token from login>'
curl -s http://localhost:8080/api/v1/auth/me -H "Authorization: Bearer $TOKEN"
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://localhost:8080/api/v1/auth/logout \
  -H "Authorization: Bearer $TOKEN"   # 204
```

### Customers

Customer emails are trimmed, lower-cased and must be unique **within an organisation** (case-insensitive). Names are trimmed and limited to 200 characters.

```bash
# Create
curl -s -X POST http://localhost:8080/api/v1/customers \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Demo Customer","email":"demo@customer.test"}'

# List (newest first)
curl -s "http://localhost:8080/api/v1/customers?page=1&per_page=20" \
  -H "Authorization: Bearer $TOKEN"

# Partial update
curl -s -X PATCH http://localhost:8080/api/v1/customers/<customerID> \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Renamed Customer"}'

# Delete (204, or 409 customer_in_use if orders reference it)
curl -s -X DELETE http://localhost:8080/api/v1/customers/<customerID> \
  -H "Authorization: Bearer $TOKEN"
```

```json
{
  "id": "1297995f-2562-4934-b55d-b7e277bce160",
  "name": "Demo Customer",
  "email": "demo@customer.test",
  "created_at": "2026-12-17T08:00:00Z",
  "updated_at": "2026-12-17T08:00:00Z"
}
```

`PATCH` accepts `name`, `email` or both; at least one is required. `null` is treated as omitted.

```json
{
  "data": [
    {
      "id": "1297995f-2562-4934-b55d-b7e277bce160",
      "name": "Demo Customer",
      "email": "demo@customer.test",
      "created_at": "2026-12-17T08:00:00Z",
      "updated_at": "2026-12-17T08:00:00Z"
    }
  ],
  "pagination": { "page": 1, "per_page": 20, "total": 3, "total_pages": 1 }
}
```

### Orders

Create an order with a customer and one or more line items:

```bash
curl -s -X POST http://localhost:8080/api/v1/orders \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{
        "customer_id": "<customerID>",
        "items": [
          {"product": "Widget", "quantity": 3, "unit_price_cents": 1999},
          {"product": "Gadget", "quantity": 1, "unit_price_cents": 450}
        ]
      }'
```

```json
{
  "id": "1fe016cb-fac7-4cd0-a255-a18513fafabc",
  "customer": {
    "id": "1297995f-2562-4934-b55d-b7e277bce160",
    "name": "Demo Customer",
    "email": "demo@customer.test"
  },
  "status": "pending",
  "total_cents": 6447,
  "items": [
    {
      "id": "f9e97246-22cd-44c7-a7e1-9a3a9a18b2f6",
      "product": "Widget",
      "quantity": 3,
      "unit_price_cents": 1999,
      "line_total_cents": 5997
    },
    {
      "id": "54cc52cb-bdc8-4416-9589-90c8302bd448",
      "product": "Gadget",
      "quantity": 1,
      "unit_price_cents": 450,
      "line_total_cents": 450
    }
  ],
  "created_at": "2026-12-17T08:00:00Z",
  "updated_at": "2026-12-17T08:00:00Z"
}
```

- `total_cents` is computed on the server as `sum(quantity * unit_price_cents)` inside the insert transaction. `line_total_cents` is derived on read. Sending `total_cents`, `status` or any other unknown field returns `400 invalid_json`; the initial status is always `pending`.
- Validation: 1–100 items; product trimmed, 1–200 characters; quantity 1–1,000,000; `unit_price_cents` 0–1,000,000,000; `customer_id` must belong to the caller's organisation.
- Orders are immutable after creation except for status transitions. There is no delete-order endpoint.

#### List, paginate and filter

```bash
curl -s "http://localhost:8080/api/v1/orders?status=pending&page=1&per_page=20" \
  -H "Authorization: Bearer $TOKEN"
```

- `status` is optional and case-insensitive: `pending`, `confirmed`, `shipped`, `delivered` or `cancelled`. Unknown values return `400 invalid_status`.
- `page` defaults to `1`; `per_page` defaults to `20`, max `100`. Invalid values return `400 invalid_pagination`.
- Results are ordered newest first (`created_at DESC, id DESC`) and include full line items. `total_pages` is `0` when `total` is `0`, and pages beyond the end return `"data": []` with the real pagination totals.

```json
{
  "data": [
    {
      "id": "a2000000-0000-4000-8000-000000000001",
      "customer": {
        "id": "a1000000-0000-4000-8000-000000000001",
        "name": "Bluebird Cafe",
        "email": "orders@bluebirdcafe.test"
      },
      "status": "pending",
      "total_cents": 11899,
      "items": [
        {
          "id": "e8f348a5-c175-40ba-911b-d51673b00933",
          "product": "Ceramic Pour-Over Set",
          "quantity": 2,
          "unit_price_cents": 4500,
          "line_total_cents": 9000
        }
      ],
      "created_at": "2026-12-17T08:00:00Z",
      "updated_at": "2026-12-17T08:00:00Z"
    }
  ],
  "pagination": { "page": 1, "per_page": 20, "total": 1, "total_pages": 1 }
}
```

#### Status workflow

```text
pending ──► confirmed ──► shipped ──► delivered
   │             │
   └─────────────┴──────► cancelled
```

| From | To | Permitted role |
| --- | --- | --- |
| `pending` | `confirmed` | admin |
| `pending` | `cancelled` | admin |
| `confirmed` | `shipped` | admin |
| `confirmed` | `cancelled` | admin |
| `shipped` | `delivered` | admin |
| `delivered`, `cancelled` | anything | — (terminal) |

Any other pair is rejected with `409 invalid_transition`, including same-status requests, skipping steps, moving backwards and leaving a terminal state. The response includes the current status, requested status and `allowed_next`. Viewers receive `403 forbidden` for valid or invalid targets.

```bash
curl -s -X PATCH http://localhost:8080/api/v1/orders/<orderID>/status \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"status":"confirmed"}'
```

A successful transition returns the updated order (`200`). Transitions run in one transaction that locks the order row with `SELECT ... FOR UPDATE`, checks the workflow and role, updates the status and writes an audit row. Two concurrent requests for the same transition therefore cannot both succeed; the loser gets `409 invalid_transition`.

#### Audit logs

`GET /api/v1/orders/{orderID}/audit-logs` returns the full history for one order in ascending order. It records `order_created` (with `from_status: null`) and every successful `status_changed`. Rejected transitions write nothing.

```json
{
  "data": [
    {
      "id": 23,
      "action": "order_created",
      "from_status": null,
      "to_status": "pending",
      "actor": {
        "id": "aaaaaaaa-0000-4000-8000-000000000001",
        "email": "admin@northwind.test",
        "full_name": "Priya Nair"
      },
      "created_at": "2026-12-17T08:00:00Z"
    },
    {
      "id": 24,
      "action": "status_changed",
      "from_status": "pending",
      "to_status": "confirmed",
      "actor": { "id": "aaaaaaaa-0000-4000-8000-000000000001", "email": "admin@northwind.test", "full_name": "Priya Nair" },
      "created_at": "2026-12-17T08:01:00Z"
    }
  ]
}
```

---

## Organisation isolation

The authenticated session resolves the caller's `organization_id`; that value is always taken from the session, never from a path, query parameter or body. Every customer, order and audit query includes `organization_id = $org`, and customer creation/updates are scoped to the caller's organisation too.

If a caller supplies another organisation's real ID (or a random guessed UUID), the resource is simply not found:

- `GET`, `PATCH`, `DELETE` on a foreign customer → `404 not_found`
- `GET` or status `PATCH` on a foreign order → `404 not_found`
- `GET` audit logs for a foreign order → `404 not_found`
- `POST /orders` with a foreign `customer_id` → `404 customer_not_found`
- List endpoints only return rows belonging to the caller's organisation

Foreign and non-existent IDs produce the same response shape and message, so IDs cannot be probed. Viewer **read** requests for foreign resources also return `404` (not `403`), which avoids confirming that a foreign row exists; viewer mutations are always rejected with `403` by role middleware before any lookup. At the schema level, `orders (organization_id, customer_id)` references `customers (organization_id, id)` so the database rejects cross-organisation links even if application checks were bypassed.

---

## Data model and migrations

SQL migrations live in [`internal/database/migrations`](internal/database/migrations) and are embedded into the binary. On startup the API acquires a PostgreSQL advisory lock, creates `schema_migrations` if needed and applies pending files once each, in filename order and each in its own transaction. Migrations are forward-only.

Tables: `organizations`, `users`, `sessions`, `customers`, `orders`, `order_items`, `order_audit_logs`.

Notable constraints:

- `users`: one `organization_id` per user, `role IN ('admin','viewer')`, unique lower-cased email globally (login is by email alone).
- `customers`: unique lower-cased email per organisation.
- `orders`: status check constraint, non-negative total, composite foreign key to the owning customer, indexes for `(organization_id, created_at DESC, id DESC)` and `(organization_id, status, created_at DESC, id DESC)`.
- `order_items`: positive quantity, non-negative unit price, stable `position` per order.
- `order_audit_logs`: scoped to organisation and order; cascades with the order.

`cmd/seed` applies migrations, hashes `SEED_PASSWORD` once and seeds in a single transaction. Reference rows are upserted by fixed UUID; existing orders are left untouched (insert uses `ON CONFLICT DO NOTHING`), so re-running the seed does not duplicate data or wipe workflow changes. Seeded orders get an audit chain matching their initial status.

---

## Tests

The suite mixes unit tests with HTTP-level integration tests against real PostgreSQL. Each integration test creates a uniquely named `orders_test_<hex>` database, runs the real migrations, starts the API on an `httptest.Server` and drops the database afterwards.

```bash
# Uses postgres://localhost:5432/postgres?sslmode=disable by default if TEST_DATABASE_URL is unset.
TEST_DATABASE_URL='postgres://localhost:5432/postgres?sslmode=disable' go test ./...

# Race detector (what CI runs)
TEST_DATABASE_URL='postgres://localhost:5432/postgres?sslmode=disable' go test -race ./...

go vet ./...
```

`TEST_DATABASE_URL` must point to a database the user can connect to and has permission to issue `CREATE DATABASE` from. The referenced database itself is not modified. The CI workflow provides a PostgreSQL 17 service and sets this variable.

Coverage highlights:

- **Auth:** login success/failure, validation, unknown fields, malformed/oversized bodies, `/me`, logout revocation, expired tokens, missing/invalid Bearer headers.
- **Rate limiting:** block after configured failures, `Retry-After` header and body, correct password still blocked during the window, other accounts unaffected, window expiry/reset in unit tests.
- **Roles:** viewers can read own data but every mutation returns `403` and changes nothing.
- **Customers:** normalisation, per-organisation uniqueness, partial update, delete protection when orders exist, 404/invalid IDs.
- **Orders:** server-computed totals, client-supplied totals rejected, validation matrix, item order and line totals.
- **Workflow:** every valid edge, skipping/same/terminal transitions, cancellation paths, audit entries, concurrent duplicate transition where exactly one request wins.
- **Listing:** pagination completeness/disjoint pages, out-of-range page, ordering, status filter, invalid filter/pagination values.
- **Isolation:** the central cross-organisation test uses real foreign IDs to attempt customer/order/audit reads, customer update/delete, order creation and status changes, then verifies from both organisations that nothing leaked or changed; guessed UUIDs return the same `404`.
- **Seed/migrations:** idempotent re-runs, counts, role coverage, total consistency, audit-chain lengths, bcrypt hashes and re-running migrations.

CI also validates `docker compose config` and builds the production image.

---

## Project layout

```text
.
├── cmd/
│   ├── api/main.go              # HTTP server entrypoint, startup migrations, graceful shutdown
│   └── seed/main.go             # seed entrypoint
├── internal/
│   ├── api/                     # router, middleware, handlers, validation, integration tests
│   ├── auth/                    # opaque token generation and in-memory login limiter
│   ├── config/                  # environment configuration
│   ├── database/                # pgx pool, migration runner, embedded SQL migrations
│   ├── domain/                  # roles, statuses and the data-driven workflow
│   ├── seed/                    # idempotent demo data
│   ├── store/                   # all SQL queries and transactions
│   └── testutil/                # isolated PostgreSQL test database helper
├── .github/workflows/ci.yml     # gofmt, vet, race tests, build, Docker checks
├── compose.yaml                 # PostgreSQL + API
├── Dockerfile                   # multi-stage, static binary, non-root runtime
├── Makefile
├── .env.example
└── AI_USAGE.md                  # how AI tools were used
```

---

## Assumptions and decisions

- **No self-service organisation/user management.** Provisioning users and organisations is out of scope; the seed script creates two organisations with an admin and a viewer each. There is no signup, password reset, user CRUD or refresh-token endpoint.
- **Two roles only.** `admin` performs all writes and transitions; `viewer` is read-only. The workflow is data-driven per transition, so adding a role such as a dispatcher who may ship but not cancel is a small change in `internal/domain/order.go`.
- **Single currency, integer minor units.** Amounts are integer cents (`*_cents`). There is no currency field, tax, shipping, discount or rounding logic. A zero-priced line item is allowed.
- **Orders are immutable except status.** No endpoint edits or deletes line items/customers on an existing order. Cancelling is a status transition, not a deletion.
- **Email rules.** Customer email is unique per organisation; user login email is unique globally and case-insensitive. Email validation is deliberately practical (dotted domain required), not full RFC 5322.
- **Sessions.** Opaque server-side sessions, SHA-256 hashed at rest, fixed TTL, no sliding renewal or refresh tokens. Login rate limiting is per instance and in-memory; a multi-instance deployment should use a shared store or edge limiter.
- **HTTP.** Local Compose serves plain HTTP; terminate TLS at a proxy in production. No CORS middleware is configured because the brief describes an API rather than a browser client. No versioning beyond the `/api/v1` prefix.
- **ID handling.** IDs are UUIDs. Malformed IDs return `400 invalid_id`; well-formed IDs not visible to the caller's organisation return `404`.
- **Audit scope.** The audit trail covers order creation and successful status changes. Customer edits and rejected transitions are not audited.
- **Operational.** Migrations run automatically at API startup under an advisory lock. Logs are structured JSON on stdout and never include credentials or tokens.
- **Optional items implemented:** audit log, login throttling on failed logins, and a GitHub Actions workflow.

See [AI_USAGE.md](AI_USAGE.md) for the note on AI tool usage.
