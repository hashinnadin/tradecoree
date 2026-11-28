# Email OTP verification

Password registrations are created with status `pending_email`. Auth sends a
cryptographically generated six-digit code to the registered address. Only a
successful verification changes the status to `active`; password login and
refresh-token issuance continue to reject all non-active accounts. Google
sign-in remains unchanged because Auth already requires Google's verified-email
claim. The status fits the existing `VARCHAR(20)` column, so this feature does
not require a database migration.

## HTTP API

Register at the existing endpoint:

```http
POST /api/v1/auth/register
Content-Type: application/json

{"email":"person@example.com","password":"a-long-password","full_name":"Person"}
```

The response includes the user ID needed by the verification endpoints; it
never includes the OTP:

```json
{
  "user_id": "7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e",
  "email": "person@example.com",
  "email_verification_required": true,
  "verification_email_sent": true
}
```

If Redis or SMTP prevents delivery after account creation,
`verification_email_sent` is `false`; the account remains pending and can use
the resend endpoint.

Verify the code:

```http
POST /api/v1/auth/verify-email
Content-Type: application/json

{"user_id":"7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e","otp":"004271"}
```

```json
{"success":true}
```

Resend a code:

```http
POST /api/v1/auth/resend-email-otp
Content-Type: application/json

{"user_id":"7e0ec9fe-65d1-4bdb-b3a1-c10a27a2621e"}
```

```json
{"accepted":true}
```

Resend is a no-op for unknown or already-active IDs. Valid IDs are subject to
the cooldown and rolling resend limit (`429` when exceeded).

## Storage and controls

Redis keys are scoped to one user and purpose:

- `auth:email-otp:{<user-id>}:email_verification:challenge` — HMAC-SHA-256
  digest with the configured OTP TTL (default 10 minutes).
- `auth:email-otp:{<user-id>}:email_verification:attempts` — attempt count,
  expiring with the challenge.
- `auth:email-otp:{<user-id>}:email_verification:resend_cooldown` — resend
  cooldown marker (default 1 minute).
- `auth:email-otp:{<user-id>}:email_verification:resend_window` — rolling
  resend count (default 1 hour; at most 5 sends).

The keyed digest includes the user ID and the `email_verification` purpose.
Verification compares it in constant time and uses Redis atomic operations so
concurrent requests cannot consume the same code. Five failed attempts
invalidate a challenge by default. Failed email delivery removes the challenge
but leaves its resend limits in place. SMTP delivery requires STARTTLS.

## Auth environment

Required:

- `EMAIL_OTP_HMAC_KEY` — at least 32 bytes of randomly generated secret key
  material. Supply it through the deployment secret manager.
- `SMTP_HOST`, `SMTP_FROM`.

Optional:

- `REDIS_ADDR` (default `localhost:6379`) and `REDIS_PASSWORD`.
- `SMTP_PORT` (default `587`), `SMTP_USERNAME`, `SMTP_PASSWORD` (configure the
  credentials together), and `SMTP_TIMEOUT` (default `10s`).
- `EMAIL_OTP_TTL` (`10m`), `EMAIL_OTP_MAX_ATTEMPTS` (`5`),
  `EMAIL_OTP_RESEND_COOLDOWN` (`1m`), `EMAIL_OTP_RESEND_WINDOW` (`1h`), and
  `EMAIL_OTP_MAX_RESENDS_PER_WINDOW` (`5`).
