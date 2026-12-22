# Corealis · `haoyuan-api`

> Decoupled Go + Gin + pure-Go SQLite backend powering [haoyuanlin.uk](https://www.haoyuanlin.uk) (`haoyuan-web`).

- **Frontend Repository**: [KDTikkly/haoyuan-web](https://github.com/KDTikkly/haoyuan-web)
- **Production Endpoint**: `https://api.haoyuanlin.uk` (Fly.io default: `https://haoyuan-api.fly.dev`)

---

## 1. Architecture & Tech Stack

`haoyuan-api` runs as a single lightweight Go binary on **Fly.io** (`nrt` region) backed by a 1GB persistent Fly Volume (`portfolio_data` → `/data/portfolio.db`).

```text
haoyuan-web (Vercel SPA) ──HTTPS/SSE──▶ haoyuan-api (Fly.io · Go 1.26 + Gin)
                                          ├── SQLite (modernc.org/sqlite, WAL, /data/portfolio.db)
                                          ├── Google ID Token Auth (google.golang.org/api/idtoken)
                                          ├── Admin Auth (bcrypt + 2h HS256 JWT + IP Rate Limit)
                                          ├── AI Chat SSE & Vision Proxy (Gemini / DeepSeek)
                                          └── Steam Web API Proxy (TTL Cache + singleflight)
```

### API Surface (`/api/v1`)
- **Health**: `GET /healthz`
- **Public Read-Only**:
  - `GET /api/v1/projects`, `GET /api/v1/projects/:id`, `GET /api/v1/projects/:id/content`
  - `GET /api/v1/experiences` (optional `?category=` filter)
  - `GET /api/v1/gaming`, `GET /api/v1/gaming/:id/review`
  - `GET /api/v1/steam/summary`, `GET /api/v1/steam/owned`, `GET /api/v1/steam/achievements/:appid`
  - `POST /api/v1/ai/chat` (SSE), `POST /api/v1/ai/vision` (4MB cap)
  - `GET /api/v1/geo`
  - `GET /api/v1/settings/theme` (`Cache-Control: no-store`)
- **Admin Auth & Protected CMS (`Authorization: Bearer <jwt>`)**:
  - `POST /api/v1/admin/google-login` (Google ID Token + exact email whitelist, 10 req / 15 min)
  - `POST /api/v1/admin/login` (bcrypt fallback, 5 req / 15 min)
  - `GET /api/v1/admin/me`
  - `POST / PUT / DELETE /api/v1/admin/projects` & `/api/v1/admin/experiences`
  - `PUT /api/v1/admin/settings/theme` (`default` | `christmas`)

---

## 2. Environment Variables

> **Security Rule**: Never commit `.env`, `.db`, or real secret values. Configure all production secrets via `fly secrets set --app haoyuan-api ...`.

| Variable | Required | Description |
| --- | --- | --- |
| `PORT` | Optional | HTTP listen port (default `8080`) |
| `DB_PATH` | Optional | SQLite database path (default `/data/portfolio.db`) |
| `ALLOWED_ORIGINS` | Recommended | Comma-separated CORS allowlist (e.g. `https://www.haoyuanlin.uk,https://haoyuanlin.uk`) |
| `ALLOWED_ORIGIN_REGEX` | Optional | Regex allowlist for Vercel preview deployments |
| `JWT_SECRET` | Yes (Admin) | Random secret (≥ 32 bytes) for HS256 Admin JWT signing |
| `GOOGLE_CLIENT_ID` | Optional | Google OAuth 2.0 Web Client ID for `/api/v1/admin/google-login` |
| `ADMIN_GOOGLE_EMAILS` | Optional | Comma-separated exact-match lowercase admin Google email whitelist |
| `ADMIN_USERNAME` | Optional | Fallback admin username (default `haoyuan`) |
| `ADMIN_PASSWORD_HASH` | Optional | bcrypt hash for fallback `/api/v1/admin/login` (generate via `go run ./cmd/hashpwd`) |
| `GEMINI_API_KEY` | Optional | Google Gemini API key for AI chat & vision endpoints |
| `DEEPSEEK_API_KEY` | Optional | DeepSeek API key for optional chat routing |
| `STEAM_API_KEY` | Optional | Steam Web API key |
| `STEAM_ID` | Optional | Steam 64-bit user ID |

---

## 3. Release Highlights

### v1.3.0 (2026-12-22)
- **Global Site Theme Persistence**: Added `site_settings` SQLite table, `internal/store/settings.go` (`default` / `christmas` whitelist validation), `GET /api/v1/settings/theme` (`Cache-Control: no-store`), JWT-protected `PUT /api/v1/admin/settings/theme`, and unit test coverage (`TestSettingsTheme_*`).

### v1.1.1 (2026-12-10)
- **2026 Experiences Seed**: Embedded `internal/seed/data/experiences.json` with 12 bilingual records (`xunlei-pikpak`, `tencent-bodian`, `sztu-engineering-physics-ra`, `qiyue-optoelectronics`, `bank-of-china`, CityU MSc, SZTU BBA, ICMC paper, ACG Club, Oxford AI/ML, DKU Optimization, Zhengda Cup) and idempotent `INSERT OR IGNORE` seeding in `SeedIfEmpty` with unit test coverage (`TestSQLiteStore_ExperiencesSeedIdempotent`).

### v1.1.0 (2026-12-08)
- **Google ID Token Admin Login**: Added `POST /api/v1/admin/google-login` powered by `google.golang.org/api/idtoken` with strict signature/audience verification, `email_verified == true` enforcement, exact-match `ADMIN_GOOGLE_EMAILS` whitelist (`403` on non-whitelisted accounts), dedicated 10 req/15m IP rate limit, and full JWT compatibility with `GET /api/v1/admin/me` and all CRUD endpoints.

### v1.0.0 (2026-12-07)
- **Decoupled Go + SQLite Backend**: Built layered `cmd/server` + `internal/{config,middleware,cache,seed,store,service,handler}` architecture using pure-Go `modernc.org/sqlite` with `//go:embed` seed data and real project coordinates.
- **Developer CMS & Auth**: Added `experiences` table and full Admin CRUD for Projects & Experiences, bcrypt + HS256 JWT authentication, `GET /api/v1/admin/me`, Steam TTL cache + `singleflight`, AI SSE streaming, and Fly.io 1GB Volume deployment (`--ha=false`).

---

## 4. Local Development & Deployment

**Prerequisites**: Go ≥ 1.24 (module targets Go 1.26)

```bash
# Run static analysis and full race-detector test suite
go vet ./...
go test -race -v ./...

# Build static Linux binary (matches Dockerfile)
CGO_ENABLED=0 GOOS=linux go build -o /tmp/server ./cmd/server

# Generate a bcrypt hash for ADMIN_PASSWORD_HASH
go run ./cmd/hashpwd

# Run locally with temporary SQLite DB
DB_PATH=/tmp/portfolio.db PORT=8080 go run ./cmd/server
```

### Production Deployment (Fly.io)
Because SQLite is mounted on a single-instance persistent Volume (`portfolio_data` → `/data`), always deploy with `--ha=false`:

```bash
fly deploy --app haoyuan-api --ha=false
fly status --app haoyuan-api
fly logs --app haoyuan-api --no-tail
```

---

## 5. Contributors & Co-developers

- **Haoyuan Lin** ([@KDTikkly](https://github.com/KDTikkly)) — Creator, Architecture & Maintainer
- **AI Co-developers** — Backend architecture, SQLite persistence, Google ID Token auth, tests, and Fly.io operations assisted by **Gemini / Antigravity** and **Claude**.
