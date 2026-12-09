# Deploy New API on Render with Neon PostgreSQL

This deployment uses one Render Docker Web Service for both the React console
and Go API. The Dockerfile builds `web/`, embeds its assets in the Go binary,
and serves the console and API from the same HTTPS origin. Neon provides the
persistent PostgreSQL database; PostgreSQL is not run inside the application
container.

The repository's `docker-compose.yml` is for local development and is not used
by Render. It contains example development credentials; do not expose that
Compose stack publicly or use those examples for production.

## 1. Create a Neon PostgreSQL project

1. Sign in to [Neon](https://console.neon.tech/) and create a project.
2. Select a region close to the Render service region.
3. Create or select a database and role for New API.
4. Open **Connect** in the Neon project and select the database and role.
5. Select the **direct** connection option and copy the full PostgreSQL
   connection string. Use the hostname without `-pooler` and keep Neon’s TLS
   options, typically `sslmode=require` and `channel_binding=require`.
6. Treat the connection string as a password. Do not commit it, put it in
   frontend configuration, or paste it into source files.

The application reads the primary database URL from `SQL_DSN`. Its existing
PostgreSQL driver accepts Neon’s `postgresql://` or `postgres://` URL, including
the TLS query parameters. New API runs schema migrations automatically at
startup; Neon recommends a direct endpoint for schema migrations because pooled
transaction-mode connections do not support all session-level operations
(see [Neon's connection pooling guidance](https://neon.com/docs/connect/connection-pooling)).
This Render deployment runs one long-lived Go service, so a direct endpoint is
suitable for both startup migrations and application traffic. Keep the
connection pool limits below modest. Leave `LOG_SQL_DSN` unset to use the same
Neon database for logs. `SQL_DSN` is essential: if it is omitted, New API
intentionally falls back to SQLite for local development, and Render's local
filesystem is ephemeral. Set it before completing the first-time setup so the
admin account and configuration are created in Neon.

## 2. Connect the repository to Render

1. Sign in to [Render](https://dashboard.render.com/) and connect your GitHub
   account if needed.
2. Choose **New + → Web Service** and select this repository and the branch to
   deploy.
3. Select **Docker** as the runtime. Use the repository root as the build
   context and `Dockerfile` as the Dockerfile path.
4. Choose a service name and a Render region close to Neon.
5. Choose an available plan. Render’s free web services can sleep when idle
   and use ephemeral local storage; Neon is the persistent database. Check
   Render’s current plan limits before using the service for production
   payments or important workloads.
6. Create the service, but add the environment variables below before relying
   on the first deployment.

Do not create a separate Render Static Site for `web/`. The Docker image serves
both the frontend and API from the same Render HTTPS domain.

## 3. Configure Render environment variables

Add these under the Render service’s **Environment** settings. Render supplies
`PORT` automatically; do not hardcode a port or replace the Docker start
command.

### Required

| Variable | Value / purpose |
| --- | --- |
| `SQL_DSN` | The Neon direct (non-pooled) PostgreSQL connection string copied from Neon. This is the persistent primary database and supports startup migrations. |
| `SESSION_SECRET` | A long, random server-side secret. Generate one locally, for example with `openssl rand -hex 32`. Keep it private and stable between deploys. |
| `SESSION_COOKIE_SECURE` | Set to `true` to use secure refresh cookies and enforce the configured HTTPS origin. |
| `SESSION_COOKIE_TRUSTED_URL` | The exact Render HTTPS origin, for example `https://your-service.onrender.com`. No path, trailing slash, or wildcard. Replace the example with the URL Render assigns to your service. |

### Recommended database connection pool limits

These are supported by the existing database pool configuration and keep a
small service from opening an excessive number of direct database connections:

| Variable | Suggested value / purpose |
| --- | --- |
| `SQL_MAX_OPEN_CONNS` | `10` — maximum open application database connections. |
| `SQL_MAX_IDLE_CONNS` | `5` — maximum idle connections kept by the application. |
| `SQL_MAX_LIFETIME` | `60` — connection lifetime in seconds. |

Adjust the pool limits to match your Neon plan and workload. The application
also closes its database pools during graceful shutdown.

### Optional

| Variable | Purpose |
| --- | --- |
| `CRYPTO_SECRET` | Optional separate encryption secret. If omitted, the application uses `SESSION_SECRET`. Keep it stable if set. |
| `TZ` | Optional timezone, such as `UTC`. |
| `DEFAULT_LANGUAGE` | Optional backend message/log language: `en`, `zh-CN`, or `zh-TW`. |
| `LOG_SQL_DSN` | Optional separate log database. Leave unset for this single-Neon-database setup. |
| `REDIS_CONN_STRING` | Optional Redis-compatible cache. It is not required for a single-instance deployment. |

### Provided by Render or the Docker image

| Name | Source / purpose |
| --- | --- |
| `PORT` | Render supplies the listening port at runtime. The Go server reads it automatically and defaults to `3000` only outside Render. |
| `HOST` | The Docker image sets this to `0.0.0.0`, so Render can route public requests to the container. |

Do not set Razorpay credentials as `VITE_*` variables or build arguments. New
API does not read Razorpay credentials from environment variables: configure
them through the authenticated New API admin dashboard after deployment.

## 4. Deploy and check the service

1. Save the environment variables. Trigger **Manual Deploy → Deploy latest
   commit**, or wait for Render’s automatic deployment.
2. In Render’s **Events** and **Logs**, confirm the Docker build and application
   startup complete without errors.
3. Open the Render service URL. The New API setup page should load from the Go
   service.
4. Optionally set the Render health check path to `/api/status`. This endpoint
   is served by the same Go service.
5. Check `https://your-service.onrender.com/api/status`; the application
   should return its normal status response.

The frontend uses same-origin API requests, so it does not need a separate API
URL or frontend service.

## 5. Create the initial administrator

On the first visit to the Render URL, complete New API’s setup page to create
the root administrator. Use a unique, strong password; do not reuse a test
password. Sign in and check that the dashboard and system settings load.

The database URL and session secrets remain on the server. Do not share the
Render environment page or Neon connection string.

## 6. Configure Razorpay Test Mode

After signing in as the root administrator:

1. Open **System Settings → Billing & Payment → Payment Gateway**.
2. Review and confirm the compliance statement to unlock payment settings.
3. Open **Razorpay top-up** and set:
   - **Razorpay Key ID**: your Razorpay Test Mode Key ID (`rzp_test_...`).
   - **API secret**: the matching Test Mode Key Secret.
   - **Webhook secret**: a separate secret you choose when creating the Razorpay
     webhook. Enter the same value in Razorpay’s webhook configuration and
     New API.
   - **INR per USD**: your chosen INR-to-USD wallet conversion rate.
   - **Minimum top-up (INR)**: the minimum amount users may add.
4. Save the payment settings.

The API secret and webhook secret are stored server-side. The browser only
needs the public Razorpay Key ID to open Checkout; it does not receive either
secret.

## 7. Configure the Razorpay webhook

In the Razorpay Dashboard, use **Test Mode → Account & Settings → Webhooks**
(menu labels may vary), then add a webhook:

- **Webhook URL**: `https://your-service.onrender.com/api/razorpay/webhook`
- **Secret**: the same webhook secret saved in New API
- **Events**: enable `payment.captured` and `order.paid`

Create this webhook in **Test Mode**; Razorpay configures Test Mode and Live
Mode webhooks separately. See [Razorpay's webhook guide](https://razorpay.com/docs/webhooks)
for current Dashboard navigation and test-event instructions, and the
[Orders webhook reference](https://razorpay.com/docs/webhooks/orders) for the
event payloads.

The webhook handler requires a publicly reachable HTTPS URL. Checkout
verification is performed by New API's backend after Razorpay Checkout returns
the payment details to the browser. The webhook handler verifies Razorpay’s
signature against the exact raw request body, then verifies payment details
with Razorpay before settling the order. Repeated checkout verifications and
webhook retries are handled idempotently; an order is credited only once.

## 8. Test a complete payment and wallet credit

1. Keep both Razorpay and New API configured with Test Mode credentials.
2. Sign in to New API as a test user and open **Wallet**.
3. Select a top-up amount that meets the configured INR minimum and click
   **Pay with Razorpay**.
4. Complete Checkout using a current Razorpay test payment method from
   [Razorpay’s test documentation](https://razorpay.com/docs/payments/payments/test-card-upi-details/).
5. Confirm the checkout returns to New API and the wallet balance updates.
6. Check the user’s billing history and the admin usage/top-up logs.
7. In Razorpay’s webhook dashboard, confirm the webhook attempt received a
   successful HTTP response. If necessary, use its retry/test action to verify
   that a repeated event does not credit the wallet again.

Do not use live payment credentials until you have tested and reviewed the
complete flow. Test payments do not move real funds.

## Troubleshooting

- **Service fails to build:** Confirm Render is using the repository root as
  Docker build context and `Dockerfile` as the Dockerfile path. Review the
  failing build step in Render logs.
- **Service fails during startup / database migration:** Verify `SQL_DSN` is
  the complete Neon direct URL (hostname has no `-pooler` suffix), including
  its password and TLS query options. Check Neon project status and credentials.
  Database errors are logged and prevent normal startup; do not remove TLS
  options to work around a connection error.
- **App works locally but Render reports it is unreachable:** Confirm the
  service is using the Dockerfile’s default start command. Render provides
  `PORT`; the image sets `HOST=0.0.0.0`. Do not replace these with
  `localhost` or a fixed public port.
- **Login or session refresh fails:** Confirm `SESSION_COOKIE_SECURE=true` and
  that `SESSION_COOKIE_TRUSTED_URL` exactly matches the current HTTPS origin
  shown by Render. If the Render service URL changes, update this variable and
  redeploy.
- **Wallet says online top-up is disabled:** Confirm compliance was accepted,
  the Razorpay Test Mode Key ID and API secret are correct, the separate
  webhook secret is set, and the conversion rate and minimum top-up are
  positive.
- **Checkout opens but the wallet is not credited:** Check the New API logs,
  the order in Razorpay Test Mode, and the webhook delivery status. Ensure the
  webhook URL is publicly accessible and exactly ends in
  `/api/razorpay/webhook`; ensure the Razorpay webhook secret matches New API
  and that `payment.captured` and `order.paid` are enabled.
- **Webhook responds with an error:** Check whether Razorpay can reach the
  Render URL, whether its signature uses the configured webhook secret, and
  whether the API secret can retrieve the captured payment. Never log or send
  either secret when requesting support.
- **The service sleeps or feels slow after being idle:** This can happen on a
  free Render web service. Its local filesystem is not persistent; keep the
  application database on Neon and do not rely on container files for
  persistence.
