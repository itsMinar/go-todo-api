# Todo REST API

A production-ready Todo REST API built with **Go standard library** (`net/http` — Go 1.22), **PostgreSQL**, and JWT authentication. No frameworks, no ORMs.

---

## Features

- **JWT authentication** — HMAC-SHA256 signed access tokens + opaque refresh tokens with rotation
- **Full CRUD** for todos with priority, status, due-date, and pagination
- **Middleware stack** — structured logging, panic recovery, CORS, in-memory rate limiting
- **Input validation** — request-level and business-rule validation with field-level error details
- **Graceful shutdown** — drains in-flight requests before exit
- **Background cleanup** — expired refresh tokens purged hourly
- **Docker / Docker Compose** — single command for local dev
- **Zero external frameworks** — only `lib/pq` (Postgres driver) and `golang.org/x/crypto/bcrypt`

---

## Project Structure

```
todo-api/
├── cmd/server/main.go          # Entry point, router, DI wiring
├── internal/
│   ├── auth/jwt.go             # Pure-Go JWT (HMAC-SHA256)
│   ├── config/config.go        # Env-var configuration
│   ├── db/db.go                # Connection pool + schema migrations
│   ├── handler/                # HTTP handlers (auth, todo, health)
│   ├── middleware/             # Auth, logger, recovery, CORS, rate-limiter
│   ├── model/model.go          # Domain types + DTOs
│   ├── repository/             # SQL data access layer
│   └── service/                # Business logic
├── Dockerfile
├── docker-compose.yml
├── Makefile
└── .env.example
```

---

## Quick Start

### Option A — Docker Compose (recommended)

```bash
# Start Postgres + API
make docker-up

# Tail logs
docker compose logs -f api
```

### Option B — Run locally

```bash
# 1. Start only Postgres
make db-up

# 2. Copy and fill in env vars
cp .env.example .env
# Edit .env — set DB_PASSWORD and JWT_SECRET

# 3. Load env and run
export $(grep -v '^#' .env | xargs)
make run
```

---

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `SERVER_HOST` | `0.0.0.0` | Bind address |
| `SERVER_PORT` | `8080` | Bind port |
| `DB_HOST` | `localhost` | Postgres host |
| `DB_PORT` | `5432` | Postgres port |
| `DB_USER` | `postgres` | Postgres user |
| `DB_PASSWORD` | **required** | Postgres password |
| `DB_NAME` | `todo_db` | Database name |
| `DB_SSLMODE` | `disable` | `disable` / `require` / `verify-full` |
| `JWT_SECRET` | **required** | Random string ≥ 32 chars (`make generate-secret`) |
| `JWT_ACCESS_TOKEN_TTL` | `15m` | Access token lifespan |
| `JWT_REFRESH_TOKEN_TTL` | `168h` | Refresh token lifespan |

---

## API Reference

### Base URL: `http://localhost:8080`

---

### Auth

#### `POST /api/v1/auth/register`

```json
// Request
{ "username": "alice", "email": "alice@example.com", "password": "Secret123" }

// 201 Created
{
  "message": "registration successful",
  "user": { "id": 1, "username": "alice", "email": "alice@example.com", "created_at": "..." }
}
```

Password rules: ≥ 8 chars, at least one uppercase, lowercase, and digit.

---

#### `POST /api/v1/auth/login`

```json
// Request
{ "email": "alice@example.com", "password": "Secret123" }

// 200 OK
{
  "access_token": "<JWT>",
  "refresh_token": "<opaque>",
  "token_type": "Bearer",
  "expires_in": 900
}
```

---

#### `POST /api/v1/auth/refresh`

```json
// Request
{ "refresh_token": "<opaque>" }

// 200 OK — new token pair (old refresh token is invalidated)
{ "access_token": "...", "refresh_token": "...", "token_type": "Bearer", "expires_in": 900 }
```

---

#### `POST /api/v1/auth/logout`

```json
// Request
{ "refresh_token": "<opaque>" }

// 200 OK
{ "message": "logged out successfully" }
```

---

#### `POST /api/v1/auth/logout-all` 🔒

Revokes all active sessions for the authenticated user.

```
// 200 OK
{ "message": "all sessions revoked" }
```

---

#### `GET /api/v1/auth/me` 🔒

```json
// 200 OK
{ "id": 1, "username": "alice", "email": "alice@example.com" }
```

---

### Todos

All todo endpoints require: `Authorization: Bearer <access_token>`

#### `POST /api/v1/todos`

```json
// Request
{
  "title": "Buy groceries",
  "description": "Milk, eggs, bread",
  "priority": "high",          // low | medium | high  (default: medium)
  "due_date": "2025-12-31T00:00:00Z"  // optional RFC3339
}

// 201 Created
{
  "id": 1, "user_id": 1, "title": "Buy groceries",
  "description": "Milk, eggs, bread", "priority": "high",
  "status": "pending", "due_date": "2025-12-31T00:00:00Z",
  "created_at": "...", "updated_at": "..."
}
```

---

#### `GET /api/v1/todos`

Query params: `page`, `page_size`, `status` (`pending`|`in_progress`|`done`), `priority` (`low`|`medium`|`high`)

```
GET /api/v1/todos?status=pending&priority=high&page=1&page_size=10
```

```json
// 200 OK
{
  "data": [ /* array of todos */ ],
  "total": 42,
  "page": 1,
  "page_size": 10,
  "total_pages": 5
}
```

---

#### `GET /api/v1/todos/{id}`

```json
// 200 OK — single todo object
```

---

#### `PATCH /api/v1/todos/{id}`

All fields optional (partial update):

```json
{
  "title": "Updated title",
  "status": "in_progress",
  "priority": "low",
  "description": "Updated desc",
  "due_date": "2026-01-15T00:00:00Z"
}
```

---

#### `DELETE /api/v1/todos/{id}`

```json
// 200 OK
{ "message": "todo deleted" }
```

---

### Health

| Endpoint | Description |
|---|---|
| `GET /health` | Version + DB status |
| `GET /readyz` | Kubernetes readiness probe |

---

## Error Format

```json
// 4xx / 5xx
{ "error": "human readable message" }

// 422 Validation errors
{
  "error": "validation failed",
  "details": {
    "title": "required",
    "priority": "must be one of: low, medium, high"
  }
}
```

---

## Production Notes

1. **TLS** — run behind a reverse proxy (Nginx, Caddy) or use `tls.ListenAndServeTLS`.
2. **DB SSL** — set `DB_SSLMODE=require` and supply certs.
3. **JWT secret** — generate with `make generate-secret`, store in a secrets manager.
4. **Rate limiting** — the built-in limiter is in-memory (per-process). Use Redis + a token bucket for multi-instance deployments.
5. **Migrations** — for production use [golang-migrate](https://github.com/golang-migrate/migrate) or [goose](https://github.com/pressly/goose) instead of the inline migrator.
6. **CORS** — update the allowed origins in `cmd/server/main.go` (`middleware.CORS([]string{"https://yourdomain.com"})`).
