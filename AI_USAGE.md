# AI usage note

I used an AI coding agent (OpenCode running DeepSeek V4.1 Flash) as the main implementer for this submission, working from the assignment brief and my choice to use Go instead of the preferred Django stack. I kept the design deliberately small: `chi` for routing, `pgx` directly with SQL, embedded migrations, no ORM and no extra framework.

## What I delegated

- Scaffolding the Go module and project layout.
- Drafting the PostgreSQL schema, constraints, indexes and migration runner.
- Writing the auth/session code, login limiter, customer and order handlers, store queries and seed command.
- Drafting the HTTP integration tests, Dockerfile, Compose file, Makefile, GitHub Actions workflow and README.
- Writing this note's first draft.

## What was checked and rewritten

- Ran `gofmt`, `go vet ./...`, `go test ./...` and `go test -race ./...` against real PostgreSQL; all tests pass.
- Ran the seed and API locally, then exercised login, customer creation, order creation, valid and invalid transitions, audit logs, viewer `403`s and a cross-organisation `404` with `curl`.
- Built and ran the stack with `docker compose up --build -d`, waited for both health checks, ran `/app/seed` inside the container and logged in through the exposed API.
- Read through the SQL and handlers and tightened the design where the first draft was too trusting or too loose: tenant IDs come only from the session, cross-tenant lookups return `404` rather than `403`, transitions lock the order row and check the role in the transaction, audit rows are written in that same transaction, and client-supplied `total_cents`/`status` are rejected as unknown fields.

## Where the AI got things wrong

- The first seed test asserted 20 audit rows; recounting the status paths gives 22 (a delivered order has four entries and a cancelled order has two). I fixed the assertion after checking the database, not the code.
- A generated test file used `bcrypt` without importing it, and an early build produced an untracked `api` binary in the repository root. Both were caught by compiling/checking `git status` and fixed; build output now goes to `bin/` or `/tmp`.
- The first Compose draft interpolated `POSTGRES_PASSWORD` straight into the API's `DATABASE_URL`, which breaks when the password contains URL-reserved characters. I changed Compose to accept an explicit `DATABASE_URL` override and documented the coupling.
- A local manual run showed timestamps serialised with a `+05:30` offset because the database session used the machine's timezone. I forced the pgx session timezone to UTC so API timestamps are consistently `Z`.
- The initial design considerations included refresh tokens, order editing/deletion and a separate service layer. None were needed for the brief, so I kept the final scope smaller and recorded the trade-offs under assumptions.

## What I would still scrutinise before or during the call

The in-memory login limiter is per API instance and trusts `RemoteAddr` (no proxy headers); a production deployment would need a shared limiter or edge protection and a trusted-proxy configuration. Sessions are opaque and revoked on logout but have no refresh/rotation flow. I would also re-check the generated SQL by hand for any new query and make sure the README stays in step with behaviour.
