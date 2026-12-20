<div align="center">

# VetMiMi — API

**The Go API behind VetMiMi, an art therapy practice in Sydney. It handles appointment booking, WebRTC video sessions, a publishing portal for the website and social channels, media, and email.**

[Website](https://vetmimi.duckdns.org) · [Web app repo](https://github.com/VetMiMi/vetmimi-next) · [Architecture](docs/architecture.md) · [Project board](https://github.com/orgs/VetMiMi/projects/1)

[![CI](https://github.com/VetMiMi/vetmimi-api/actions/workflows/ci.yml/badge.svg)](https://github.com/VetMiMi/vetmimi-api/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white)
![PostgreSQL 17](https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat-square&logo=postgresql&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-asynq-DC382D?style=flat-square&logo=redis&logoColor=white)
![Gin](https://img.shields.io/badge/Gin-HTTP-008ECF?style=flat-square&logo=gin&logoColor=white)
![WebRTC](https://img.shields.io/badge/WebRTC-signaling-333333?style=flat-square&logo=webrtc&logoColor=white)

<br>

[![A visitor books a session in English and Burmese, a second booking for the same time is refused, and Daw Mi manages her week in the admin](docs/evidence/intro-video.gif)](docs/evidence/intro-video.mp4)

</div>

---

## Screens

Captured from the real site and API running locally with demo data; every name is made up.

| Home, English | Home, မြန်မာ, on a phone |
|---|---|
| <img src="docs/screenshots/home-en.webp" width="420" alt="Home page in English with Daw Mi's artwork behind the heading"> | <img src="docs/screenshots/home-my-phone.webp" height="262" alt="Home page in Burmese on a phone"> |
| **Booking: review and send** | **Same time, second visitor: refused, offered the next times** |
| <img src="docs/screenshots/booking-review.webp" width="420" alt="Booking step 4: the request to review before sending"> | <img src="docs/screenshots/slot-taken.webp" width="420" alt="That time is no longer available, with the next five free times"> |
| **Admin: weekly hours and days off on one page** | **Admin: appointments and what needs attention** |
| <img src="docs/screenshots/admin-availability-calendar.webp" width="420" alt="Availability calendar showing days off, changed hours and bookings per day"> | <img src="docs/screenshots/admin-appointments.webp" width="420" alt="Appointments with a needs-attention panel and pending requests"> |

## About

VetMiMi is Daw Mi's art therapy practice in Sydney. This repository is its backend: one Go binary that owns the database, admin sign-in, booking rules, video signaling, content and email. The Next.js app in [vetmimi-next](https://github.com/VetMiMi/vetmimi-next) is the only thing that calls it over HTTP. The one exception is the video WebSocket, which browsers open directly with a short-lived ticket.

It is designed for its real scale: one practitioner, tens of appointments a month, and one or two admins. It also aims to be correct under concurrency, and it never logs a client's personal data.

## Find your way around

### The folders

| Path | What it holds |
|---|---|
| `cmd/api/` | `main`: one binary with four modes (`api`, `worker`, `create-user`, `healthcheck`); `api.go` wires every feature's routes |
| `internal/web/` | What every route shares: the router, route groups, service key, sign-in and role checks, rate limits, binding and error responses |
| `internal/booking/` | Services, availability, slots, appointments and their background tasks |
| `internal/video/` | Video rooms, room tickets and the WebSocket signalling hub |
| `internal/content/` | The publishing portal: posts, channel versions, workflow, publishing |
| `internal/media/` | Image uploads, resizing and the S3 bucket |
| `internal/comms/` | Email rows, templates, delivery through Resend or SMTP, contact enquiries |
| `internal/auth/` | Admin accounts, sign-in (password and TOTP), sessions, roles, lockout |
| `internal/signin/` | The sign-in routes: sign in, sign out, the current user |
| `internal/health/` | `/healthz` and `/readyz` |
| `internal/meta/`, `internal/linkedin/` | Connecting and posting to Facebook and Instagram, and to LinkedIn |
| `internal/assistant/` | The Gemini client, and AI suggestions for posts |
| `internal/chat/` | The website chatbot: one Gemini call a turn, cards filled from real services, times and articles |
| `internal/db/` | sqlc output (generated); `queries/` holds the SQL you edit |
| `internal/config/` | Environment variables, read and checked once at start-up |
| `internal/postgres/` | The pgx pool and the migrations |
| `internal/queue/` | asynq tasks, the queue and the worker |
| `internal/settings/` | The `settings` table: rules Daw Mi can change without a deploy |
| `internal/idempotency/` | `Idempotency-Key` storage for creates |
| `internal/tokens/` | Session tokens, signed links, booking references, OAuth state |
| `internal/secretbox/` | AES-256-GCM for stored secrets (TOTP secrets, OAuth tokens) |
| `internal/ratelimit/` | Fixed-window request counters in Redis |
| `internal/listing/` | Keyset cursors and search for the admin lists |
| `internal/apperr/` | Typed errors with a stable code |
| `internal/clock/` | The current time, fixed in tests |
| `internal/webtest/` | Handler tests: a feature's routes behind the real middleware |
| `internal/pgtest/`, `internal/redistest/` | A test database per test binary, and Redis for tests |
| `migrations/` | goose SQL migrations, embedded in the binary |
| `deploy/` | Dockerfile, Compose, Caddy, coturn and Terraform for the live host |
| `scripts/` | `gate.sh`, the machine-wide lock |
| `docs/` | Architecture, data model, social setup guides, ADRs |

Each feature folder holds its routes, handlers and rules together: `handler.go` lists every route with its role and rate limit, `http_*.go` holds the handlers with their request and response structs, and the other files hold the rules. [`STYLE.md`](STYLE.md) shows the pattern.

### How a request flows

A visitor asks for an appointment: `POST /public/appointments`.

1. **Route.** `Routes` in `internal/booking/handler.go` registers `r.Public.POST("/public/appointments", r.Limit(requestLimit), h.requestAppointment)`. `runAPI` in `cmd/api/api.go` builds the router and calls each feature's `Routes`.
2. **Middleware**, in order:
   - every route (`web.NewRouter`): `requestID`, `logRequests`, `recoverPanics`, `securityHeaders`
   - the `Public` group (`web.NewRoutes`): `Timeout` (30 s), `MaxBody` (64 KiB), `ServiceKey`, then 1,200 requests a minute per service key
   - the route: `requestLimit`, 5 per 10 minutes per visitor IP
3. **Handler.** `requestAppointment` in `internal/booking/http_public.go` reads the `Idempotency-Key` header, binds the body into `requestInput` with `web.BindJSON` (a bad field answers `400` and names the field), and builds a `booking.Request`.
4. **Domain.** `booking.RequestAppointment` in `internal/booking/requests.go` opens one transaction (`inSchedule`, which takes the schedule lock). It checks the idempotency key, the settings, the service, the booking window and the slot, then calls `InsertAppointment` and `AppendEvent`.
5. **SQL.** `InsertAppointment` and `LockSchedule` live in `internal/db/queries/appointments.sql`; sqlc generates `internal/db/appointments.sql.go`. If the exclusion constraint rejects an overlap, `refusal` in `internal/booking/booking.go` turns it into `409 slot_unavailable`.
6. **Email row.** `notifyRequested` calls `comms.Queue` (`internal/comms/comms.go`), which inserts a `communications` row in the same transaction and returns a `comms:deliver` task. Booking adds a `booking:expire-hold` task.
7. **After commit.** The handler calls `h.afterCommit`, which puts the tasks on Redis, and answers `201` with the receipt. Any error goes through `web.Error` (`internal/web/errors.go`), which writes an `application/problem+json` body.
8. **Worker.** `comms.Tasks.Deliver` (`internal/comms/deliver.go`, registered in `cmd/api/worker.go`) locks the row, renders `templates/request_received.<locale>.tmpl`, sends it through Resend with the row id as the idempotency key, and marks it `sent`. If Redis lost the task, `comms:sweep` finds the row within 5 minutes.

### Coming from Spring?

The layers are the same; they are grouped by feature instead of by kind.

| Spring | Here | For `POST /public/appointments` |
|---|---|---|
| Controller | `internal/<feature>/http_*.go`, routes in `handler.go` | `requestAppointment` in `http_public.go` |
| Service | `internal/<feature>/` | `RequestAppointment` in `requests.go` |
| Repository | `internal/db/`, generated by sqlc from `queries/*.sql` | `InsertAppointment` in `queries/appointments.sql` |
| Entity | `internal/db/models.go`, generated | `db.Appointment` |
| DTO | Structs written beside the handler | `requestInput` in `http_public.go` |

A Go folder is one package, and every file in it sees the others, so file names
only help the reader: `internal/booking/reschedule.go` holds everything about
rescheduling, and `reschedule_test.go` sits beside it. Go discourages
`controllers/`, `services/` and `models/` folders because two packages may not
import each other, and working around that needs interfaces nobody else uses.

### Add an endpoint in 5 steps

1. **Query.** Add the SQL to `internal/db/queries/<table>.sql` and run `make generate`. A schema change is a new migration (`make migrate-new NAME=...`).
2. **Domain.** Write the function in its `internal/<feature>`. It takes `context.Context` and a pool or `db.Querier`, and returns `apperr` errors.
3. **Handler.** Write it in the feature's `http_*.go`, with its request and response structs beside it: bind, call the domain function, write JSON.
4. **Route.** Add one line to `Routes` in the feature's `handler.go`, on the right group (`Public`, `PublicLarge`, `Admin` or `Slow`), under its roles (`r.Admin(auth.BookingAdmin)`) and, if it needs its own, a rate limit (`r.Limit`).
5. **Tests.** A success and a failure test for the domain function against real PostgreSQL, and a handler test through `internal/webtest`. If the JSON changed, update the site's types in `vetmimi-next` in the same change set.

## Features

**Booking**
- **Services**, each bookable either directly or by enquiry, with durations and buffer times before and after a session.
- **Availability** from weekly hours, date overrides and blocks. Available slots are calculated in Sydney time and handle daylight saving correctly: the repeated hour in April and the missing hour in October are both tested.
- **Public booking requests** are safe to retry, because each one carries an idempotency key. If the slot was taken in the meantime, the API offers up to 5 alternative times within the next 14 days.
- **A pending request holds its slot** for 48 hours by default, until Daw Mi confirms or declines it.
- Admins can confirm, decline, reschedule, cancel, complete, mark a no-show, add notes and create appointments manually. Every change is checked against a status table and protected against two admins editing at once.
- **A CSV export** of up to a year of appointments, for backup. It opens in Excel with Burmese names intact and never includes the private admin note.
- **Clients manage their own appointment from a private link:** view it, cancel it, or ask to reschedule.
- **Contact enquiries**, plus a daily purge of old records (after 24 months by default).

**Video sessions**
- A private room is created for each confirmed online appointment. It opens 15 minutes before the start and closes 60 minutes after the end.
- Joining takes a 5-minute room ticket. The API relays offers, answers and ICE candidates over a WebSocket, and issues time-limited TURN credentials for coturn. Nothing is recorded.

**Publishing portal**
- **Posts** have versions for the website, Facebook, Instagram and LinkedIn. Each post goes through an editorial workflow: idea, draft, review, approved, scheduled, published.
- **Approval checks each platform's rules.** For example, Instagram needs an image and allows at most 2,200 characters and 30 hashtags, and a True Story needs the client's consent.
- **Publishing** to a Facebook Page, its Instagram account and LinkedIn through OAuth connections. The website version becomes a public article and the site refreshes it. If a channel isn't connected, Daw Mi gets the text to post herself.
- **AI suggestions** draft each channel's version and translations through the Gemini API. This is optional and turns off cleanly without a key.

**Website chat**
- **A chatbot for visitors** (`POST /public/chat`) answers from the site's own text through the Gemini API. The model writes a short reply and picks what to show; the API fills each pick with real services, free times, articles and page links, and drops what matches nothing.
- **Guardrails are part of it:** it is not a therapist, gives no clinical advice, flags a crisis so the site shows the emergency contacts, and never asks for health details. Nothing is stored. It is limited per visitor and per day, and off without a key.

**Media and email**
- **Image uploads** up to 20 MiB. EXIF data is stripped and the image is rotated upright, then resized to 1600, 800 and 400 px JPEGs in an S3-compatible bucket.
- **Transactional email** through Resend, or any SMTP server such as Gmail until the practice has a domain: 12 kinds of message, each in English and Burmese, with appointment reminders.
- **A failed email can be sent again**, to the visitor's current address, or recorded as handled by phone; either clears it from the dashboard.

**Admin auth**
- **Sign-in needs** email, password (argon2id) and a **TOTP** code; accounts created with `--no-totp` sign in with the password alone until two-step setup moves into the admin website.
- **Sessions** expire after 12 hours idle or 7 days at most.
- **Lockouts and rate limits** slow down repeated failed sign-ins.
- **Roles:** site admin, booking admin and content editor.

## How it's built

- **The database prevents double-booking.** Each appointment stores the time it blocks, buffers included, and a PostgreSQL exclusion constraint rejects any overlap:

  ```sql
  EXCLUDE USING gist (practitioner_id WITH =, busy_range WITH &&)
    WHERE (status IN ('pending', 'confirmed'))
  ```

  A rejected overlap becomes a `409 slot_unavailable` response with alternative times. Changes to availability and new bookings also take turns through an advisory lock. A test races two writers for the same slot and checks that only one wins.
- **A pending request *is* the hold.** Its expiry time is stored on the row, and a CHECK constraint ties it to the pending status. The worker expires it on time, and a 5-minute sweep catches anything missed. A reschedule is a single `UPDATE`, so the new time is secured before the old one is released.
- **Emails are durable records** ([ADR-006](docs/adr/006-communications-as-durable-records.md)). Email rows are written in the same transaction as the change that caused them, and only the row id is queued. A sweep rebuilds anything Redis lost, the row id is Resend's idempotency key, and reminders are re-checked at the moment they are sent.
- **Links are safe even if the database leaks.** Manage and join links are derived with HMAC-SHA256 from a stored seed. The database keeps only the seed and a hash of each link, so a database dump contains no working links.
- **Every route says who may call it.** A feature's `handler.go` lists its routes in one place, each on a group (service key or signed in) with the role it needs and its rate limit. Request structs carry their validation rules as tags, unknown fields are refused, and errors are `application/problem+json` with stable codes.
- **Signaling** ([ADR-007](docs/adr/007-one-to-one-webrtc-with-go-signaling.md)): one connection per role per room, a reconnect replaces the old socket, frames are capped at 16 KiB, and the hub re-reads room state every 30 s so the worker can end sessions.
- **Privacy-preserving rate limits.** Requests are counted in fixed windows in Redis under hashed keys, so no IP address or email address is stored. Sign-in fails closed when Redis is down; other requests fail open.
- **Plain, readable HTTP code** ([ADR-011](docs/adr/011-gin-with-handwritten-structs.md)). Handlers and their JSON structs are written by hand with Gin; the web app keeps matching TypeScript types by hand, and a change to a JSON shape updates both in the same change set.

## Tech stack

| Layer | Technology |
|---|---|
| Language | Go 1.27, one binary with `api`, `worker`, `create-user` and `healthcheck` modes |
| HTTP | Gin (routing, binding, validation through go-playground/validator), coder/websocket |
| Data | PostgreSQL 17 (pgx, sqlc, goose migrations embedded in the binary), `btree_gist` exclusion constraints |
| Jobs | Redis + asynq (email, reminders, hold expiry, publishing, sweeps, retention) |
| Integrations | Resend or SMTP (email), S3-compatible storage, coturn (TURN), Meta Graph API, LinkedIn API, Gemini API |
| Security | argon2id, TOTP (pquerna/otp), AES-256-GCM for stored secrets (`secretbox`), HMAC-derived tokens |
| Quality | `go test -race`, real-PostgreSQL integration tests, staticcheck, golden-file email templates |

## Architecture

```mermaid
flowchart LR
  next["vetmimi-next<br/>(server side)"] -->|"X-Service-Key or<br/>Bearer session"| api["api mode<br/>Gin"]
  browser["Browser"] -.->|"video WebSocket<br/>5-min ticket"| api
  api --> pg[("PostgreSQL 17")]
  api -->|"enqueue after commit"| redis[("Redis")]
  redis --> worker["worker mode<br/>asynq"]
  worker --> pg
  worker --> resend["Resend"]
  worker --> social["Meta / LinkedIn"]
  worker -->|"revalidate tags"| next
  api --> s3[("S3 bucket")]
```

The database has 20 migrations. Statuses are `text` with a `CHECK`, admin-edited rows carry a `version` for optimistic locking, and translatable text is a `jsonb` with `en` and `my` keys.

[`docs/architecture.md`](docs/architecture.md) has the components, the error codes, the roles and walkthroughs of booking, confirmation, reminders, video join and publishing. [`docs/data-model.md`](docs/data-model.md) has every table.

## Getting started

**Prerequisites:**
- Go 1.27
- PostgreSQL 17 and Redis (Homebrew is fine; Docker isn't needed locally)
- *optional:* an S3-compatible endpoint such as MinIO, for media uploads

```sh
brew services start postgresql@17 && brew services start redis
createdb vetmimi && createdb vetmimi_test
make tools
cp .env.example .env
set -a; . ./.env; set +a
make dev
```

- `make tools` installs the pinned sqlc, goose and staticcheck.
- Fill in `.env`. Nothing loads it for you, so `set -a; . ./.env; set +a` exports it into your shell.
- `make dev` runs the API on `:8080` and migrates on start. Check it with `curl localhost:8080/healthz`.
- Run `make worker` in a second terminal for background jobs.

**Create the first admin.** Run this in a terminal (it needs a TTY):

```sh
go run ./cmd/api --mode create-user --email you@example.com --name "Your Name" \
  --roles site_admin --practitioner
```

It asks for a password twice, prints an `otpauth://` URI for your authenticator app, and saves nothing until you enter a valid code. `--practitioner` marks the person appointments are booked with, and booking needs exactly one. Running it again for the same email resets the password and TOTP secret and signs that user out everywhere. `--no-totp` skips the authenticator step and saves (or resets to) a password-only account.

**Environment variables:** [`.env.example`](.env.example) lists each one with its purpose.

| Group | Variables |
|---|---|
| Always required | `DATABASE_URL`, `REDIS_URL`, `SERVICE_KEY`, `SIGNING_SECRET` (32+ bytes), `TOTP_ENCRYPTION_KEY` (base64 of 32 bytes), `PUBLIC_API_URL`, `SITE_URL` |
| Required in production | `SITE_REVALIDATE_SECRET`, `EMAIL_FROM`, `RESEND_API_KEY` (or `SMTP_HOST`, `SMTP_USERNAME`, `SMTP_PASSWORD` with `EMAIL_PROVIDER=smtp`), `MEDIA_S3_*`, `MEDIA_PUBLIC_URL`, `TURN_HOST`, `TURN_SECRET` |
| Optional | `META_APP_ID` + `META_APP_SECRET`, `META_CONFIG_ID`, `LINKEDIN_CLIENT_ID` + `LINKEDIN_CLIENT_SECRET`, `GEMINI_API_KEY`, `PORT`, `LOG_LEVEL` |
| Tests | `DATABASE_URL_TEST`, `REDIS_URL_TEST` |

On startup the config check reports every problem at once and never prints a value. In development, email without a Resend key is only logged, without contents, and media uploads are refused when no bucket is configured.

**Calling it:** public routes need the `X-Service-Key: $SERVICE_KEY` header (for example `GET /public/booking/services`). Admin routes need a `Bearer` token from `POST /auth/sessions`.

Setting up the social connections: [`docs/meta-setup.md`](docs/meta-setup.md), [`docs/linkedin-setup.md`](docs/linkedin-setup.md).

## Testing

```sh
make test-pkg PKG=./internal/booking
make gate
go test ./internal/comms -update
```

- `make test-pkg` tests one package. Use it while you work.
- `make gate` is lint, the whole suite, build and the generated-code drift check, behind the machine-wide lock. CI runs the same. Run it once before you push.
- `-update` rewrites the email golden files in `internal/comms/testdata`.

What the tests promise:

- **About 380 tests in 86 files.** Integration tests run against **real PostgreSQL**, with no mocks: each test binary gets its own migrated database, which is dropped afterwards. If the test databases aren't configured, the run fails rather than skipping.
- **Every external API is tested against a fake HTTP server:** Resend, Meta, LinkedIn and Gemini.
- **Each behaviour gets a success test and a failure test**, and anything touching scheduling gets a concurrency test.
- **CI** (`.github/workflows/ci.yml`) also runs the deployment checks (shellcheck, the deploy and compose tests, `caddy validate`, an image build, `terraform validate`) and the Conventional Commits check.

## Deployment

The runbook is [`deploy/README.md`](deploy/README.md); the decisions are [ADR-010](docs/adr/010-live-host-on-ec2-with-the-website.md) and [ADR-005](docs/adr/005-cheap-live-host-and-fargate-target.md).

- **Live host:** one AWS EC2 `t4g.small` in Mumbai (`deploy/terraform/live`), running Docker Compose with the API and worker (one image), the website, PostgreSQL 17, Redis 7, Caddy and coturn.
- **Releases:** after CI passes on `main`, `release.yml` builds an arm64 image, pushes it to ECR through GitHub's OIDC role and deploys over SSH. A release that fails its health check within a minute is rolled back.
- **Backups and alarms:** a nightly `pg_dump` to a private S3 bucket, kept 30 days; CloudWatch emails the owner on failed status checks, high CPU, memory or disk.
- **Fargate target:** the same images on ECS Fargate across two Availability Zones, behind CloudFront and an Application Load Balancer, with RDS PostgreSQL Multi-AZ and ElastiCache Redis (`deploy/terraform/demo`). It is applied for one evidence session and destroyed the same day, because it costs about US$5 a day against the live host's few dollars a month.

### Deployment evidence

From the Fargate session on 2026-10-11. Screenshots have the account id replaced on the page before capture, and [`cli-evidence.txt`](docs/evidence/cli-evidence.txt) has it replaced with `<account>`.

| Claim | Evidence |
|---|---|
| The API and the website each run as two Fargate tasks in two Availability Zones, healthy behind the load balancer | [Target group](docs/evidence/aws-alb-targets.webp): 2 healthy targets, one in `ap-southeast-2a` and one in `ap-southeast-2b`. [ECS cluster](docs/evidence/aws-ecs-service.webp): 3 services, 5 tasks running. `cli-evidence.txt`, "ECS tasks" and "Target health" |
| PostgreSQL 17 is Multi-AZ and encrypted | [RDS configuration](docs/evidence/aws-rds-multi-az.webp): Multi-AZ Yes, secondary zone `ap-southeast-2a`, encryption enabled. `cli-evidence.txt`, "RDS" |
| A rolling deploy drops no requests | `cli-evidence.txt`, "Rolling deploy under load": 201 of 201 health checks returned HTTP 200 during a forced redeploy, 06:08:56 to 06:11:37 UTC. The ECS events below it show the new tasks registering before the old ones drain |
| The API scales on CPU | `cli-evidence.txt`, "Autoscaling": target tracking at 60% CPU, 2 to 4 tasks |
| Failures alert by email | [CloudWatch alarms](docs/evidence/aws-cloudwatch-alarms.webp): 5xx and unhealthy-host alarms for the API and the website, database free storage, all OK with actions enabled |
| Spend is capped and watched | [Budget](docs/evidence/aws-budget.webp): US$25 a month, filtered on the `Project: vetmimi` tag |
| The site works end to end on Fargate over HTTPS | [Home page](docs/evidence/app-home-on-fargate.webp) and [booking page](docs/evidence/app-booking-on-fargate.webp), whose services come from the API and RDS. `cli-evidence.txt`, "HTTPS via CloudFront": HTTP/2 200 for the API, the site and its health check |

## Project status

The foundation, booking and contact, video, and the publishing portal milestones are complete. Launch work is in progress: deployment and backups, a runbook and handover guide, and Daw Mi's review of the English and Burmese emails.

Manual meeting links are not served yet: confirming an appointment accepts `meetingLink` and ignores it. See the [project board](https://github.com/orgs/VetMiMi/projects/1) and [open issues](https://github.com/VetMiMi/vetmimi-api/issues).

## Documentation

- [`docs/architecture.md`](docs/architecture.md): components, request lifecycle, error codes, roles, background jobs
- [`docs/data-model.md`](docs/data-model.md): tables and constraints
- [`docs/adr/`](docs/adr): decision records 001–011
- [`STYLE.md`](STYLE.md): how a feature's routes, handlers and rules are written
- [`AGENTS.md`](AGENTS.md): the working agreement and code style
