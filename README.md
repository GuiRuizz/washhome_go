# Wash Home API

Backend REST API for the Wash Home on-demand car wash app, written in Go with
[Gin](https://gin-gonic.com/), [GORM](https://gorm.io/) and
[Stripe](https://stripe.com/). It is a port of the sibling Flutter application's
domain model and provides routes for both **customers** (place and track washes)
and **service providers** (accept jobs, update progress, receive payouts).

- Email/password and Google Sign-In
- Server-side pricing (vehicle multiplier + add-ons + percentage coupon)
- Full order lifecycle with provider location tracking
- Stripe card and Pix payments, Stripe Connect Express payouts, webhooks
- SQLite out of the box, PostgreSQL for production

---

## Tech stack

| Concern        | Choice                                                        |
| -------------- | ------------------------------------------------------------- |
| HTTP           | Gin `v1.12`                                                   |
| Persistence    | GORM `v1.31`                                                  |
| Database       | SQLite (`github.com/glebarez/sqlite`, pure Go) or PostgreSQL  |
| Auth           | JWT access tokens (`golang-jwt/jwt/v5`) + rotating refresh tokens |
| Payments       | `stripe-go/v82` (PaymentIntents, Connect, Transfers, Refunds) |
| Google Sign-In | `google.golang.org/api/idtoken`                               |
| Passwords      | bcrypt (`golang.org/x/crypto`)                                |

---

## Project layout

```
cmd/api/                 Application entrypoint (config, DB, HTTP server, graceful shutdown)
internal/
  config/                Environment loading (.env supported)
  database/              DB connection, auto-migration, idempotent seed
  dto/                   Request/response payloads and model -> DTO conversions
  handlers/              Gin HTTP handlers
  httpx/                 Response envelope, pagination and typed errors
  middleware/            JWT auth, role guard, CORS, request ID, rate limiting
  models/                GORM domain models and enum values
  router/                Route map and dependency wiring (+ end-to-end tests)
  security/              Password hashing, JWT and opaque token helpers
  services/              Business logic (auth, catalog, orders, payments, providers)
```

---

## Getting started

Requirements: **Go 1.27+**.

```bash
# 1. Create your environment file
cp .env.example .env

# 2. Run the API (creates and seeds washhome.db on first start)
go run ./cmd/api
```

The server listens on `http://localhost:8080` by default.

```bash
curl http://localhost:8080/healthz
# {"data":{"environment":"development","status":"ok"}}
```

### Build a binary

```bash
go build -o bin/washhome-api ./cmd/api
./bin/washhome-api
```

### Run the test suite

```bash
go test ./...
```

The tests boot the full router against a throwaway SQLite database and cover the
health checks, catalog, auth lifecycle (register/refresh/reset/logout), vehicle
and address CRUD, the complete booking flow (pricing, accept, status
progression, cash settlement, review) and provider earnings.

The storage tests run against the local disk. To also run them against MinIO:

```bash
docker compose up -d minio
STORAGE_TEST_S3_ENDPOINT=http://localhost:9000 go test ./internal/storage/
```

Row locks (`SELECT ... FOR UPDATE`) only exist on Postgres. To run the router
tests there, point `TEST_POSTGRES_URL` at a **throwaway** database (each test
drops and recreates its `public` schema) and run the packages one at a time:

```bash
docker exec washhome-postgres psql -U washhome -d postgres -c "CREATE DATABASE washhome_test"
TEST_POSTGRES_URL="postgres://washhome:washhome@localhost:5440/washhome_test?sslmode=disable" go test -p 1 ./internal/router/
```

---

## Configuration

All values are read from the environment; a local `.env` file is loaded
automatically without overriding variables already present in the process.

| Variable                    | Default                                   | Description |
| --------------------------- | ----------------------------------------- | ----------- |
| `APP_ENV`                   | `development`                             | `production` enables Gin release mode and stricter checks. |
| `PORT`                      | `8080`                                    | HTTP port. |
| `LOG_LEVEL`                 | `info`                                    | `debug`, `info`, `warn`, `error`. |
| `DATABASE_URL`              | `washhome.db`                             | SQLite file path or PostgreSQL DSN. **Required in production.** |
| `DB_DRIVER`                 | auto                                      | `sqlite` or `postgres`. Auto-detected from `DATABASE_URL`. |
| `SEED_DATABASE`             | `true`                                    | Seed the catalog on startup. |
| `SEED_DEMO`                 | `true`, `false` in production             | Also seed demo accounts and sample products. Needs `SEED_DATABASE`. |
| `SEED_DEMO_PASSWORD`        | `123456`                                  | Password of the demo accounts when they are created. With `SEED_DEMO` in production it is **required** (12 to 72 characters). |
| `ADMIN_EMAIL` / `ADMIN_PASSWORD` | _(empty)_                            | Creates the first admin on startup (password: 12 to 72 characters). An existing account is never changed. |
| `JWT_SECRET`                | dev fallback                              | **Required in production**, minimum 32 characters. |
| `JWT_ACCESS_TTL`            | `30m`                                     | Access token lifetime. |
| `JWT_REFRESH_TTL`           | `720h`                                    | Refresh token lifetime. |
| `PASSWORD_RESET_TTL`        | `15m`                                     | Password recovery code lifetime. |
| `RESEND_API_KEY`            | _(empty)_                                 | Enables e-mails when set. |
| `EMAIL_FROM`                | _(empty)_                                 | Sender, such as `Wash Home <no-reply@example.com>`. Required with `RESEND_API_KEY`. |
| `GOOGLE_CLIENT_IDS`         | _(empty)_                                 | Comma-separated allowed Google OAuth client IDs. |
| `GOOGLE_MAPS_API_KEY`       | _(empty)_                                 | Places API (New) key: address search outside Brazil. Empty turns it off. |
| `STRIPE_SECRET_KEY`         | _(empty)_                                 | Enables Stripe when set. |
| `STRIPE_PUBLISHABLE_KEY`    | _(empty)_                                 | Returned by `GET /api/v1/config`. |
| `STRIPE_WEBHOOK_SECRET`     | _(empty)_                                 | Required to validate webhooks. |
| `STRIPE_CURRENCY`           | `brl`                                     | Stripe currency of the store. Washes use the currency of the order. |
| `UPLOAD_DIR`                | `uploads`                                 | Where photos are stored when `S3_ENDPOINT` is empty. |
| `S3_ENDPOINT`               | —                                         | S3-compatible server URL, such as `http://localhost:9000` (MinIO) or `https://<account>.r2.cloudflarestorage.com`. Empty keeps photos on disk. |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | —                                   | Bucket credentials; required with `S3_ENDPOINT`. |
| `S3_BUCKET`                 | `washhome`                                | Created on startup when missing. |
| `S3_REGION`                 | `us-east-1`                               | Use `auto` for Cloudflare R2. |
| `PLATFORM_FEE_PERCENT`      | `15`                                      | Percentage kept by Wash Home per settled order. |
| `DETAIL_CNAES`              | `4520005`                                 | CNAEs (main or secondary) a CNPJ needs to open a detail shop, comma separated. |
| `BRASILAPI_URL`             | `https://brasilapi.com.br`                | CNPJ lookup for detail shops. |
| `STRIPE_CONNECT_REFRESH_URL`| `FRONTEND_URL/provider/stripe/refresh`    | Stripe Connect onboarding refresh URL. |
| `STRIPE_CONNECT_RETURN_URL` | `FRONTEND_URL/provider/stripe/return`     | Stripe Connect onboarding return URL. |
| `FRONTEND_URL`              | `http://localhost:3000`                   | Used for generated links. |
| `CORS_ORIGINS`              | `*`                                       | Comma-separated allowed origins. |

> In production set `APP_ENV=production`, a strong `JWT_SECRET`, explicit
> `CORS_ORIGINS`, and a PostgreSQL `DATABASE_URL`.

---

## Database

Migration runs automatically on startup via GORM `AutoMigrate`. The seed is
idempotent and inserts:

- **Services** – Lavagem Simples (R$ 40), a Seco (R$ 50), Completa (R$ 70),
  Premium (R$ 110). Detalhamento has no fixed price: detail shops quote it. Customers order detail in the
  booking flow: it lists only the shops open at the pickup time (each shop sets its days
  and hours) with a free driver (each pickup takes one for 2 hours), customers pick from the
  shop's own options, and the catalog add-ons they pick are
  quoted by the shop.
- **Add-ons** – motor, ar-condicionado, vidros, bancos
- **Vehicle multipliers** – hatch 1.0, sedan 1.15, suv 1.3, pickup 1.4, van 1.5, moto 0.6
- **Motorcycles** – Lavagem Completa and the AC, glass and seat add-ons are car only (`carOnly` in the
  catalog); orders for a moto with them get 422
- **Coupon** – `BEMVINDO10` (10%)
- **Store** – the Wash Home seller and 7 categories with subcategories

With `SEED_DEMO` (the default outside production) it also inserts:

- **Demo accounts**
  - Customer: `demo@washhome.com` / `123456` (with a seeded vehicle and address)
  - Provider: `provider@washhome.com` / `123456`
    (detail shop "Costa Detail": Mon–Fri 08:00–18:00, 1 driver)
  - Provider 2: `provider2@washhome.com` / `123456` (detail shop "Brilho Express": Sat 08:00–12:00,
    2 drivers). Saturday after 12:00 no shop is free, to see the empty list.
  - Admin: `admin@washhome.com` / `123456`
  - Sponsor: `sponsor@washhome.com` / `123456` (seller "AutoBrilho Distribuidora", 12% commission)
- **Sample products** – 21: 16 from Wash Home and 5 from the demo sponsor (published, pending review and draft)

To start fresh with SQLite, stop the server and delete `washhome.db` (plus the
`-shm`/`-wal` files). Disable seeding with `SEED_DATABASE=false`.

### PostgreSQL

A local PostgreSQL 17 is provided by `docker-compose.yml` (host port 5440,
override with `POSTGRES_PORT`):

```bash
docker compose up -d
export DB_DRIVER=postgres
export DATABASE_URL="postgres://washhome:washhome@localhost:5440/washhome?sslmode=disable"
go run ./cmd/api
```

Or with your own server:

```bash
export DB_DRIVER=postgres
export DATABASE_URL="postgres://user:password@localhost:5432/washhome?sslmode=disable"
go run ./cmd/api
```

MySQL is not supported.

## Deploy (Railway)

Railway builds the `Dockerfile` on its own. The image runs with
`APP_ENV=production`, so demo data stays off.

1. Create a project with a **PostgreSQL** database and a service from this
   repository.
2. Create a Cloudflare R2 bucket and an API token that can read and write it.
   Files saved on the container's disk are lost on every deploy.
3. Set the service variables:

   | Variable | Value |
   | --- | --- |
   | `DATABASE_URL` | `${{Postgres.DATABASE_URL}}` |
   | `JWT_SECRET` | output of `openssl rand -hex 32` |
   | `ADMIN_EMAIL` / `ADMIN_PASSWORD` | the first admin; remove both after the first start |
   | `FRONTEND_URL` / `CORS_ORIGINS` | the website URL, such as `https://app.example.com` |
   | `S3_ENDPOINT` | `https://<account>.r2.cloudflarestorage.com` |
   | `S3_ACCESS_KEY` / `S3_SECRET_KEY` / `S3_BUCKET` | from R2 |
   | `S3_REGION` | `auto` |
   | `RESEND_API_KEY` / `EMAIL_FROM` | see [Password recovery](#password-recovery) |
   | `STRIPE_*`, `GOOGLE_CLIENT_IDS` | see [Configuration](#configuration) |

4. In the service settings, set the health check path to `/readyz`, keep **one
   replica** (the login rate limit is in memory) and leave serverless/sleep
   **off**: background jobs expire orders and process payouts.
5. In Stripe, point the webhook at `https://<api-domain>/webhooks/stripe`.

For a public demonstration, set `SEED_DEMO=true` and a `SEED_DEMO_PASSWORD`,
leave `ADMIN_*` empty and use Stripe **test** keys. Changing the password later
does not change accounts that already exist.

`SEED_DEMO=false` does not delete demo accounts that are already in a database.
Start production on an empty one.

---

## Photo storage

Profile and completion-dispute photos go to an S3-compatible bucket when
`S3_ENDPOINT` is set, and to `UPLOAD_DIR` otherwise. The same code works with
MinIO, Cloudflare R2, Backblaze B2 and AWS S3; only the variables change.

For local development, `docker-compose.yml` runs MinIO (API on port 9000,
console on http://localhost:9001, user `washhome`, password
`washhome-dev-secret`). MinIO no longer publishes images to Docker Hub, so the
compose file uses Chainguard's build (`cgr.dev/chainguard/minio`).

```bash
docker compose up -d minio
export S3_ENDPOINT=http://localhost:9000 S3_ACCESS_KEY=washhome S3_SECRET_KEY=washhome-dev-secret
go run ./cmd/api   # logs: "file storage ready" backend="s3 bucket washhome"
```

The API fails to start if the bucket can't be reached. Photos are always served
through the API, never straight from the bucket:

- Profile photos are public at `GET /api/v1/media/avatars/...`. Each upload
  gets a new name, so responses are cached forever.
- Dispute photos need the Washer who sent them or an admin.

Photo URLs that start with `media/` are paths on this API, so clients resolve
them against the API base URL. Other URLs, like the Google account picture, are
absolute.

---

## Authentication

1. `POST /api/v1/auth/register` or `POST /api/v1/auth/login` returns an
   `accessToken` (JWT, short-lived) and a `refreshToken` (opaque, rotated).
2. Send the access token on protected routes:
   `Authorization: Bearer <accessToken>`.
3. When the access token expires, call `POST /api/v1/auth/refresh` with the
   refresh token. The old refresh token is revoked and a new pair is issued.
4. `POST /api/v1/auth/logout` revokes the supplied refresh token.

Refresh tokens are stored only as SHA-256 hashes.

### Password recovery

`POST /api/v1/auth/forgot-password` e-mails a 6-digit code, and
`POST /api/v1/auth/reset-password` takes `email`, `code` and `newPassword`. The
answer to the first is the same whether or not the account exists.

- A code lasts `PASSWORD_RESET_TTL`, works once and takes 5 guesses. Only the
  latest one is valid, and only its HMAC is stored.
- Each account can ask for one code a minute and 5 an hour.
- Resetting the password ends every open session.

E-mails go through [Resend](https://resend.com)'s HTTP API (Railway blocks SMTP
on the Hobby plan). Verify your domain there, then set `RESEND_API_KEY` and
`EMAIL_FROM`. The template and logo live in `internal/mailer/assets`.

Without a key no e-mail is sent. Outside production the response then carries
the code in `resetCode`, so the flow can be tested locally.

### Google Sign-In

Set `GOOGLE_CLIENT_IDS` to the comma-separated client IDs accepted by your app
(web/iOS/Android). The client obtains a Google **ID token** and sends it:

```json
POST /api/v1/auth/google
{ "idToken": "<google id token>", "role": "customer" }
```

The token is validated server-side; the account is created or linked by Google
subject/e-mail. `role` is only used when creating a new account (`customer` or
`provider`).

---

## API conventions

Base path: `/api/v1` (except health checks and the Stripe webhook).

### Success envelope

```json
{ "data": { "...": "..." } }
```

Paginated responses add `meta`:

```json
{
  "data": [ ... ],
  "meta": { "page": 1, "pageSize": 20, "total": 42, "totalPages": 3 }
}
```

Pagination query params: `page` (default `1`) and `pageSize` (default `20`,
max `100`).

### Error envelope

```json
{ "error": { "code": "validation_error", "message": "o campo email é obrigatório" } }
```

Common codes: `bad_request`, `validation_error`, `unauthorized`, `forbidden`,
`not_found`, `conflict`, `rate_limited`, `stripe_error`, `internal_error`.

### Languages

The API answers in Portuguese by default and in English when `Accept-Language`
prefers it (`en`, `en-US`...). It translates error messages, services, add-ons,
seeded store categories, tutorials, wallet notes, cancellation reasons and the
password recovery e-mail. Texts written by people (products, reviews, notes)
stay as they were written, and error `code`s never change.

Portuguese is the source, in the code and in the database;
`internal/i18n/english.go` maps each text to English. A test fails when a new
message has no English. The goal and store panels (`/admin/goals`,
`/admin/store`, `/sponsor`) always get the stored text, because they edit it.

### Concurrency and idempotency

- `POST /orders` and `POST /store/checkout` accept an `Idempotency-Key` header
  (up to 64 characters, e.g. a UUID made once per form). Sending the same key
  again, even at the same moment, returns the order created first instead of a
  new one. The web app sends one; the header is optional.
- Status changes are compare-and-set updates on the status that was read
  (optimistic locking): two Washers accepting the same wash, a completion racing
  a cancellation, or a double tap apply once, and the other request gets `409`.
- Cancelling a store order and updating its deliveries lock the order row
  (pessimistic locking), so stock goes back and the refund happens once.
- Checkout claims the cart rows and reserves stock with `stock >= quantity`
  inside one transaction: two checkouts of the same cart make one order.
- Stripe calls that move money (payment intents, refunds, Washer transfers) send
  an idempotency key, so retries never charge, refund or pay twice.

### Money and timestamps

- All amounts are stored as `int64` in the **minor unit** of their currency
  (cents; whole yen for JPY) and exposed both as people read them (`price`,
  `total`, `amount`, …) and as `*Cents` fields. Prefer the `*Cents` fields for
  exact arithmetic, and always read them together with `currency`.
- Timestamps are ISO-8601. `scheduledAt` accepts RFC3339 and Dart/Flutter
  variants; when no timezone is supplied the server's local timezone is used.

---

## Endpoints

Roles: **public**, **auth** (any logged-in user), **customer**, **provider**.

### System

| Method | Path               | Auth   | Description |
| ------ | ------------------ | ------ | ----------- |
| GET    | `/healthz`         | public | Liveness. |
| GET    | `/readyz`          | public | Readiness (pings DB). |
| POST   | `/webhooks/stripe` | public | Stripe webhook (signature verified). |

### Configuration & catalog

| Method | Path                              | Auth   | Description |
| ------ | --------------------------------- | ------ | ----------- |
| GET    | `/api/v1/config`                  | public | Stripe/Google flags, publishable key, platform fee, payment methods. |
| GET    | `/api/v1/catalog`                 | public | Services and add-ons with their prices for `?country=` (default `BR`). |
| GET    | `/api/v1/countries`               | public | Countries where washes are on sale, and their currency. |
| GET    | `/api/v1/catalog/time-slots`      | public | Hourly slots 08:00–18:00 for `?date=YYYY-MM-DD` (closed Sundays). |
| POST   | `/api/v1/catalog/coupons/validate`| public | Validate a coupon code. |
| GET    | `/api/v1/providers`               | public | List providers; `?available=true` filters available ones. |
| GET    | `/api/v1/providers/:id`           | public | Provider profile by user ID. |

### Auth

| Method | Path                          | Auth   | Description |
| ------ | ----------------------------- | ------ | ----------- |
| POST   | `/api/v1/auth/register`       | public | Create an account. |
| POST   | `/api/v1/auth/login`          | public | Email/password login. |
| POST   | `/api/v1/auth/google`         | public | Google ID token login. |
| POST   | `/api/v1/auth/refresh`        | public | Rotate refresh token. |
| POST   | `/api/v1/auth/logout`         | public | Revoke a refresh token. |
| POST   | `/api/v1/auth/forgot-password`| public | E-mail a password recovery code. |
| POST   | `/api/v1/auth/reset-password` | public | Set a new password with the code. |

Auth routes are rate limited per IP (60 requests/minute).

### Profile

| Method | Path                               | Auth | Description |
| ------ | ---------------------------------- | ---- | ----------- |
| GET    | `/api/v1/users/me`                 | auth | Current user (includes provider profile when present). |
| PATCH  | `/api/v1/users/me`                 | auth | Update name or phone. `photoUrl` still accepts an external URL. `tutorialDone: true` hides the tips shown after login. |
| GET    | `/api/v1/tutorials`                | auth | How-to cards of the caller's role (customer or Washer; empty for the others). Becoming a Washer resets `tutorialDone`. |
| PUT    | `/api/v1/users/me/photo`           | auth | Multipart `photo` (JPG/PNG/WebP up to 5 MB): replaces the profile photo and deletes the previous upload. |
| DELETE | `/api/v1/users/me/photo`           | auth | Removes the profile photo. |
| GET    | `/api/v1/media/avatars/:user/:file` | public | A profile photo. |
| POST   | `/api/v1/users/me/become-provider` | auth | Upgrade to provider and create/update the provider profile. |

### Vehicles (customer data)

| Method | Path                              | Auth | Description |
| ------ | --------------------------------- | ---- | ----------- |
| GET    | `/api/v1/vehicles`                | auth | List vehicles. |
| POST   | `/api/v1/vehicles`                | auth | Create a vehicle. `color` is the name shown to people; optional `colorHex` (`#rrggbb`) paints the 3D model. |
| GET    | `/api/v1/vehicles/:id`            | auth | Get a vehicle. |
| PUT    | `/api/v1/vehicles/:id`            | auth | Update a vehicle. |
| DELETE | `/api/v1/vehicles/:id`            | auth | Delete a vehicle. |
| POST   | `/api/v1/vehicles/:id/primary`    | auth | Mark as primary. |

### Addresses

| Method | Path                     | Auth | Description |
| ------ | ------------------------ | ---- | ----------- |
| GET    | `/api/v1/addresses`      | auth | List addresses. |
| POST   | `/api/v1/addresses`      | auth | Create an address. |
| GET    | `/api/v1/addresses/:id`  | auth | Get an address. |
| PUT    | `/api/v1/addresses/:id`  | auth | Update an address. |
| DELETE | `/api/v1/addresses/:id`  | auth | Delete an address. |
| GET    | `/api/v1/cep/:cep`       | auth | Look up a Brazilian CEP via ViaCEP. |
| GET    | `/api/v1/places`         | auth | Address suggestions abroad (`country`, `q`, `kind=postal_code\|address`, `session`). Empty without a Google key. |
| GET    | `/api/v1/places/:id`     | auth | The picked suggestion split into the address fields. |

### Orders

| Method | Path                                | Auth     | Description |
| ------ | ----------------------------------- | -------- | ----------- |
| GET    | `/api/v1/orders`                    | auth     | Customer: own orders. Provider: assigned orders. `?status=` filters. |
| GET    | `/api/v1/orders/:id`                | auth     | Order details (customer, assigned provider or admin). |
| POST   | `/api/v1/orders`                    | customer | Create an order (server-side pricing). `409 price_changed` when `expectedTotalCents`/`expectedCurrency` no longer match. |
| POST   | `/api/v1/orders/quote`              | customer | Price an order without creating it. |
| POST   | `/api/v1/orders/:id/cancel`         | auth     | Cancel an active order. |
| GET    | `/api/v1/orders/:id/review`         | auth     | Get the order review. |
| POST   | `/api/v1/orders/:id/review`         | customer | Review a completed order. |
| GET    | `/api/v1/orders/:id/payment`        | auth     | Get the payment for an order. |
| POST   | `/api/v1/orders/:id/payment-intent` | customer | Create/reuse a Stripe intent (or cash record). |
| POST   | `/api/v1/orders/:id/payment/confirm`| customer | Confirm the intent server-side (used for Pix). |

### Provider

| Method | Path                                  | Auth     | Description |
| ------ | ------------------------------------- | -------- | ----------- |
| GET    | `/api/v1/provider/me`                 | provider | Own provider profile. |
| PATCH  | `/api/v1/provider/me`                 | provider | Update profile, location and photo. |
| POST   | `/api/v1/provider/me/availability`    | provider | Toggle availability. |
| GET    | `/api/v1/provider/earnings`           | provider | Earnings summary and payment list. |
| POST   | `/api/v1/provider/connect/onboarding` | provider | Create Stripe Connect account + onboarding link. |
| GET    | `/api/v1/provider/orders`             | provider | Assigned orders. |
| GET    | `/api/v1/provider/orders/available`   | provider | Unassigned `requested` orders. |
| POST   | `/api/v1/orders/:id/accept`           | provider | Accept a requested order. |
| POST   | `/api/v1/orders/:id/advance`          | provider | Advance to the next status, up to `washing`. Completing needs the customer's code. |
| POST   | `/api/v1/orders/:id/complete`         | provider | `{ "code": "AB3K9Z" }`: completes the order with the customer's 6-character code and settles the payment. 5 wrong codes lock it. |
| POST   | `/api/v1/orders/:id/completion-dispute` | provider | Multipart `reason` + 1–6 `photos` (JPG/PNG/WebP, 5 MB each) when the customer won't share the code. Support reviews it. |
| GET    | `/api/v1/disputes/:id/photos/:n`      | provider (owner), admin | A dispute photo. |
| PATCH  | `/api/v1/orders/:id/status`           | provider | Set a later status explicitly. |
| POST   | `/api/v1/orders/:id/location`         | provider | Update live provider coordinates. |

### Admin

| Method | Path                  | Auth  | Description |
| ------ | --------------------- | ----- | ----------- |
| GET    | `/api/v1/admin/pricing` | admin | Base prices, countries and every final price. |
| PUT    | `/api/v1/admin/pricing` | admin | Save prices and countries, with the `version` that was read. `409 pricing_changed` if someone saved first; `409 large_change` when a price changes by more than 30%, until `confirmLargeChange: true`. |
| POST   | `/api/v1/admin/pricing/preview` | admin | The final prices of unsaved changes. |
| GET    | `/api/v1/admin/pricing/history` | admin | Who changed what, when, before and after. |
| POST   | `/api/v1/admin/pricing/countries` | admin | Add a country (starts inactive). |
| PATCH  | `/api/v1/admin/pricing/countries/:code` | admin | `{ "active": true }`. |
| DELETE | `/api/v1/admin/pricing/countries/:code` | admin | Only a country that was never used. |
| GET    | `/api/v1/admin/stats` | admin | One currency at a time (`currency`, default `BRL`). Orders, revenue (completed orders) and top washers. Query: `from`, `to` (`YYYY-MM-DD`, default last 30 days, max 2 years) and `groupBy` (`day` \| `week` \| `month`, weeks start on Monday). |
| GET    | `/api/v1/admin/disputes` | admin | Completion disputes. Query: `status` (`pending` default, or `all`). |
| POST   | `/api/v1/admin/disputes/:id/approve` | admin | `{ "note"? }`: completes the order and releases the Washer's payment. |
| POST   | `/api/v1/admin/disputes/:id/reject` | admin | `{ "note" }` (required): the order stays in `washing`. |

### Store (marketplace)

Customers and Washers buy from the same catalog. Products belong to a
**seller**: Wash Home itself (`seller-washhome`) or a **sponsor** with its own
panel. Prices are in cents only (`priceCents`, `totalCents`, …). Product photos
are served by the API at `media/products/:product/:file`.

Public catalog (no login):

| Method | Path | Description |
| ------ | ---- | ----------- |
| GET | `/api/v1/store/categories` | Active categories as a two-level tree. |
| GET | `/api/v1/store/featured` | Up to 8 featured products. |
| GET | `/api/v1/store/products` | Paginated search. Query: `q` (name, summary, description, SKU, brand), `category` (slug or id, includes subcategories), `brand` (comma-separated), `minPrice`/`maxPrice` (cents), `inStock`, `sort` (`price_asc`, `price_desc`, `best_selling`, `newest`; default ranks sponsored, then featured), `page`, `pageSize` (max 60). |
| GET | `/api/v1/store/products/facets` | Brands with counts and the price range for the same filters. |
| GET | `/api/v1/store/products/:slug` | `{ product, related }`; accepts the slug or the id. |
| GET | `/api/v1/media/products/:product/:file` | Product photo. |

Buyers (`customer`, `provider`):

| Method | Path | Description |
| ------ | ---- | ----------- |
| GET | `/api/v1/store/cart` | Cart with line totals and a `problem` per line that cannot be bought. |
| PUT | `/api/v1/store/cart/items/:productId` | `{ quantity }`; `0` removes the line. |
| DELETE | `/api/v1/store/cart` | Empties the cart. |
| POST | `/api/v1/store/checkout` | `{ addressId, paymentMethod: pix \| creditCard }`. Reserves stock, splits the order per seller, empties the cart and returns `{ order, clientSecret?, publishableKey? }`. |
| GET | `/api/v1/store/orders` | The buyer's orders (paginated). |
| GET | `/api/v1/store/orders/:id` | One order with each seller's delivery; syncs the payment with Stripe. |
| POST | `/api/v1/store/orders/:id/pay` | `{ paymentMethod }`: reuses or creates the PaymentIntent. |
| POST | `/api/v1/store/orders/:id/cancel` | Unpaid orders only; stock goes back. |

Store panel, served twice with the same handlers: under `/api/v1/admin/store`
for admins (every seller) and under `/api/v1/sponsor` for sponsors (their own
seller only; other sellers' records answer 404):

| Method | Path | Description |
| ------ | ---- | ----------- |
| GET, POST | `…/products` | List (query as the catalog plus `status`, and `sellerId` for admins) and create. New products are drafts. |
| GET, PATCH, DELETE | `…/products/:id` | Read, update and soft-delete. `featured`, `sponsored` and `sellerId` are admin-only fields. |
| POST | `…/products/:id/status` | `{ status }`. A sponsor sends a product to `pending_review`; it can publish on its own only after an admin approved it once. |
| POST | `…/products/:id/images` | Multipart `images` (JPG, PNG or WebP, 5 MB each, 12 per product). |
| DELETE | `…/products/:id/images/:index` | Removes one photo. |
| PUT | `…/products/:id/images/order` | `{ order: [2, 0, 1] }`; the first photo is the cover. |
| GET | `…/products/:id/history` | Change log with author. |
| GET | `…/deliveries` | The seller's part of paid orders. Query: `status`. |
| GET | `…/deliveries/:id` | One delivery with buyer and address. |
| POST | `…/deliveries/:id/status` | `{ status: processing \| shipped \| delivered, trackingCode? }`, forward only. `cancelled` is admin-only and refunds that part. |
| GET | `…/stats` | Sales, commission, net amount, catalog counts, daily series and top products. Query: `days` (1–365, default 30). |

Admin only (`/api/v1/admin/store`): `GET/POST /categories`,
`PATCH/DELETE /categories/:id`; `GET/POST /sellers` (creating a sponsor also
creates its login), `PATCH /sellers/:id` (commission, plan, suspension);
`GET /orders` (query `status`, `q`), `GET /orders/:id`, `POST /orders/:id/cancel`
(refunds paid orders when nothing was shipped). Sponsor only: `GET /api/v1/sponsor/me`.

Notes:

- Shipping is free (`shippingCents` is 0); the field is there for a future
  freight integration.
- Unpaid orders keep their stock reserved until the buyer or an admin cancels
  them; there is no automatic expiry yet.
- A suspended sponsor loses panel access and its products leave the catalog.

---

## Domain model

### Roles

`customer`, `provider`, `admin`, `sponsor` (store partner; created by an admin).

### Order status

`requested` → `accepted` → `onTheWay` → `arrived` → `washing` → `completed`
(plus `cancelled`).

- Providers accept only `requested`, unassigned orders while available.
- Status must move forward; `advance` walks the happy path.
- Customers may cancel only while `requested` or `accepted`.
- Cancelling refunds a paid Stripe payment and marks cash payments refunded.
- Completing an order settles the payment (cash is marked paid; card/Pix trigger
  a Connect transfer).

### Payment methods

`pix`, `creditCard`, `cash`.

### Payment states

`pending`, `requires_action`, `processing`, `paid`, `failed`, `cancelled`,
`refunded`.

### Vehicle types

`hatch`, `sedan`, `suv`, `pickup`, `van`, `moto` (validated on vehicle and address
payloads).

### Address kinds

`home`, `work`, `other`.

### Pricing

```
wash     = round(service.basePriceCents × vehicleMultiplier)
local(x) = x × rate × factor, rounded to the country's step
price    = max(local(wash), country minimum) + Σ local(addOn.priceCents)
discount = round(price × coupon.percent / 100)
total    = price − discount
```

BRL is the only base. `internal/pricing` holds the whole calculation, in
integers. The country is the one of the address where the wash happens, not the
customer's language. An administrator edits base prices, rates, factors,
minimums and rounding at `/admin/pricing`; nothing is cached, so a saved price
is valid at once. Each order keeps its amounts, currency, rate and factor, so
later changes never touch it. Pix, the store, detail and goals are only in BRL.

Outside Brazil a Washer needs no Pix key: each currency has its own wallet
balance and becomes a payout that the admin sends by another means.

In Brazil the rate and factor are 1. Example with the seeded data: Lavagem Completa
(7000) for a sedan (×1.15) plus motor add-on (4000) = **12050** cents; with
`BEMVINDO10` the discount is **1205** and the total is **10845** cents.

---

## Usage examples

### Register

```bash
curl -X POST http://localhost:8080/api/v1/auth/register \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Marina Almeida",
    "email": "marina@example.com",
    "phone": "11988887777",
    "password": "secret123",
    "role": "customer"
  }'
```

```json
{
  "data": {
    "user": {
      "id": "…",
      "name": "Marina Almeida",
      "email": "marina@example.com",
      "phone": "11988887777",
      "role": "customer",
      "emailVerified": false,
      "createdAt": "2026-01-01T12:00:00Z"
    },
    "accessToken": "eyJ…",
    "refreshToken": "0F3…",
    "tokenType": "Bearer",
    "expiresIn": 1800
  }
}
```

### Create an order

```bash
curl -X POST http://localhost:8080/api/v1/orders \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "vehicleId": "<vehicle id>",
    "addressId": "<address id>",
    "serviceId": "srv-completa",
    "addOnIds": ["add-motor"],
    "scheduledAt": "2026-01-05T10:00:00Z",
    "paymentMethod": "pix",
    "couponCode": "BEMVINDO10",
    "notes": "Portão azul"
  }'
```

The response is the full order, including `priceCents`, `discountCents`,
`totalCents`, `status` (`requested`) and the computed `service`/`addOns`.

### Create a Pix/card payment intent

```bash
curl -X POST http://localhost:8080/api/v1/orders/<order id>/payment-intent \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"method": "pix"}'
```

The response contains `payment`, `paymentIntentId`, `clientSecret`,
`publishableKey` and (when applicable) `payment.nextAction` with the Pix QR
code. For Pix, `POST /api/v1/orders/<order id>/payment/confirm` confirms the
intent server-side.

### Provider accepts and advances an order

```bash
curl -X POST http://localhost:8080/api/v1/provider/me/availability \
  -H "Authorization: Bearer $PROVIDER_TOKEN" \
  -H "Content-Type: application/json" -d '{"isAvailable": true}'

curl -X POST http://localhost:8080/api/v1/orders/<order id>/accept \
  -H "Authorization: Bearer $PROVIDER_TOKEN"

# Move through onTheWay → arrived → washing → completed
curl -X POST http://localhost:8080/api/v1/orders/<order id>/advance \
  -H "Authorization: Bearer $PROVIDER_TOKEN"
```

---

## Payments and Stripe

Stripe is optional for local development. If `STRIPE_SECRET_KEY` is empty, card
and Pix payment routes return `503 service_unavailable`, while cash orders still
work fully.

### Setup

1. Create a Stripe account and copy the secret/publishable keys into `.env`.
2. Enable **Connect Express** and set the onboarding return/refresh URLs (or let
   them default from `FRONTEND_URL`).
3. Configure a webhook endpoint pointing to `POST /webhooks/stripe` and copy the
   signing secret into `STRIPE_WEBHOOK_SECRET`.

For local development:

```bash
stripe listen --forward-to localhost:8080/webhooks/stripe
```

### Flow

- **Card**: `POST /orders/:id/payment-intent` with `{"method":"creditCard"}`
  returns a `clientSecret`; the client confirms with Stripe.js.
- **Pix**: create the intent, then call `payment/confirm` to receive the QR code
  in `payment.nextAction`.
- **Cash**: a pending payment record is created automatically; it is marked paid
  when the provider completes the order.

### Provider payouts (Stripe Connect)

1. The provider calls `POST /api/v1/provider/connect/onboarding` and is
   redirected to the returned Stripe-hosted URL.
2. Stripe sends `account.updated`; the API sets `stripeOnboarded` when charges
   and payouts are enabled.
3. When a paid order is completed, the API transfers the provider share
   (`total − platform fee`) to the provider's Connect account and records the
   transfer and payout timestamps.

If the provider is not onboarded, settlement is skipped and logged; the earnings
remain **pending** in `/api/v1/provider/earnings`. Cash earnings are reported as
`cash_collected`.

### Webhook events handled

`payment_intent.succeeded`, `payment_intent.processing`,
`payment_intent.payment_failed`, `payment_intent.canceled`,
`payment_intent.requires_action`, `charge.refunded`, `account.updated`.

Events are idempotent: each Stripe event ID is persisted in
`stripe_webhook_events` and ignored on retry.

---

## Flutter integration notes

- Mirror the response models from `internal/dto`; enum string values match the
  Flutter `@JsonValue`s (`onTheWay`, `creditCard`, `pix`, `cash`, …).
- Use `GET /api/v1/config` at startup to decide whether to show card/Pix
  options and to obtain the Stripe publishable key.
- Send `Authorization: Bearer <accessToken>` and refresh on `401` using the
  stored refresh token. Persist only the refresh token securely.
- Prefer `*Cents` fields for money calculations; the reais fields are provided
  for display convenience.
- `scheduledAt` accepts the ISO-8601 strings produced by Dart's
  `DateTime.toIso8601String()`.
- Use `/api/v1/catalog/time-slots?date=YYYY-MM-DD` to build the scheduling UI.

---

## Notes and limitations

- Rate limiting is in-memory and per process; use a shared store (e.g. Redis)
  for multi-instance deployments.
- Admin routes cover stats and completion disputes; there is no user management yet.
- MySQL is intentionally unsupported.
