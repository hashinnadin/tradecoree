# Google Authentication

TradeCore accepts a Google **ID token** from the frontend at `POST /api/v1/auth/google`:

```json
{"id_token":"<Google ID token>"}
```

Auth verifies Google’s signature and standard claims (issuer, audience, and expiry), then requires `email_verified=true`. It uses the verified token’s `sub` as the account identity. The browser must not send a separate email or name to establish identity. Auth returns the same `user_id`, `email`, `access_token`, and `refresh_token` contract as password login; refresh and logout work unchanged.

## Configuration

Set `GOOGLE_CLIENT_ID` in the Auth service environment to the OAuth **Web application client ID** used by the frontend. Do not put a client secret or private credential in this project. The configured client ID is the expected token audience. Auth fails at startup when it is missing.

## Account behavior

- A known Google `sub` signs into its linked TradeCore user.
- An unknown `sub` with a new verified email creates a user and Google identity in one database transaction.
- An unknown `sub` whose email already belongs to another user returns HTTP 409. We deliberately do not link on email alone; a separate flow must require the existing user to authenticate before linking.
- Google-created users have no password hash. Password login returns the usual invalid-credentials response until the user sets a password through a future password-setup flow.
- Unique constraints on user email, identity `sub`, and identity `user_id` protect against duplicate accounts.

## Database

Auth currently runs GORM `AutoMigrate` at startup. The corresponding reviewable SQL change is `services/auth/migrations/002_google_identities.up.sql`; it makes `password_hash` nullable and adds `google_identities` with a cascading user foreign key. The down migration is safe only after Google-only users have been given a local password.

## Local request

After starting PostgreSQL, Auth, and the API Gateway, send the Google ID token obtained from Google Identity Services:

```http
POST /api/v1/auth/google
Content-Type: application/json

{"id_token":"eyJ..."}
```

Use the returned access token as `Authorization: Bearer ...`; pass the refresh token to the existing refresh/logout endpoints. Do not paste real ID tokens into logs or source control.

## Tests

Run `go test ./services/auth/... ./services/api-gateway/...`. Token verifier unit tests cover required verifier inputs. Database identity creation and collision behavior require PostgreSQL; the repository currently has no dedicated Auth integration-test database harness. For an end-to-end check, sign in once with a new Google account, sign in again with the same account (same TradeCore user ID), and try an existing password account’s email with an unlinked Google identity (HTTP 409).
