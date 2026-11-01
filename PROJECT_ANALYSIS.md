# TradeCore Project Analysis

**Review date:** 2026-11-01  
**Review type:** Static review of the repository. Tests were not run for this review.

## Executive summary

TradeCore is a Go backend for an Indian equities paper-trading platform. The repository currently has a useful backend foundation: an Auth service, an HTTP API Gateway, and a Wallet service. Auth issues RS256 access tokens and rotating refresh tokens; the gateway validates access tokens; the wallet maintains INR balances and transaction history in PostgreSQL and uses gRPC with mutual TLS between the gateway and wallet.

The code is **not yet the complete platform described in the larger project plan**. There is no implemented User Profile, Order, Market Data, Portfolio, Notification, or WebSocket service in the repository snapshot. The wallet is also not yet initialized with the INR 1,000,000 starting funds in that plan: new wallets are created with zero balance.

**Assessment:** promising learning-project MVP, with good security and consistency patterns in parts of the wallet path. Address the Auth gRPC transport, refresh-token failure sequence, and wallet idempotency race before treating it as ready for broader deployment.

## Current architecture

```mermaid
flowchart LR
  Client[Client / Postman] -->|HTTP :8080| GW[API Gateway]
  GW -->|gRPC :50051, currently plaintext| AUTH[Auth Service]
  GW -->|gRPC :50052, mutual TLS| WAL[Wallet Service]
  AUTH --> AUTHDB[(Auth PostgreSQL)]
  WAL --> WALDB[(Wallet PostgreSQL)]
```

Auth and Wallet own separate PostgreSQL data. The gateway is the browser/API edge. Auth uses GORM `AutoMigrate`; Wallet applies an embedded, versioned SQL migration at startup.

## Implemented scope

| Area | Present implementation | Current boundary |
|---|---|---|
| Auth | Register, login, refresh, logout over gRPC; Argon2id password hashes; RS256 access JWTs; hashed, rotating refresh tokens | No email verification, MFA, or access-token revocation endpoint |
| API Gateway | Gin HTTP API; auth and wallet routes; JWT validation; converts gRPC errors to HTTP responses | Listens on `:8080`; gateway-to-auth gRPC uses insecure transport credentials |
| Wallet | Create/lazy-create wallet, balance, virtual deposit/withdraw, transaction history, reserve/release | No order execution/capture; wallet creation starts at zero |
| Persistence | PostgreSQL, GORM, row locks and balance constraints | Auth and Wallet use different schema migration approaches |
| Contracts | Auth and Wallet protobuf definitions and generated Go stubs | No profile/order/market-data contracts in this snapshot |
| Tests | Auth password tests and Wallet service/handler/config tests exist | Test suite was not executed during this review; Wallet tests require a dedicated PostgreSQL test database |

## Current HTTP API

All public HTTP routes are registered in `services/api-gateway/cmd/main.go`.

| Method | Path | Auth | Purpose |
|---|---|---|---|
| `POST` | `/api/v1/auth/register` | No | Create account; fields: `email`, `password`, `full_name` |
| `POST` | `/api/v1/auth/login` | No | Login; returns user ID, access token, refresh token |
| `POST` | `/api/v1/auth/refresh` | No | Rotate refresh token and issue tokens |
| `POST` | `/api/v1/auth/logout` | No | Revoke refresh token |
| `GET` | `/api/v1/protected` | Bearer access token | Gateway authentication smoke check |
| `GET` | `/api/v1/wallet/balance` | Bearer access token | Read or create the caller's wallet |
| `POST` | `/api/v1/wallet/deposit` | Bearer access token | Add simulated funds; body requires `amount` and `idempotency_key` |
| `POST` | `/api/v1/wallet/withdraw` | Bearer access token | Withdraw simulated funds; body requires `amount` and `idempotency_key` |
| `GET` | `/api/v1/wallet/transactions` | Bearer access token | History; optional `limit` and `offset` |
| `POST` | `/api/v1/wallet/reserve` | Bearer access token | Reserve funds for an order ID |
| `POST` | `/api/v1/wallet/release` | Bearer access token | Release reserved funds for an order ID |

Wallet amount inputs are decimal INR strings (for example, `"100.50"`). The wallet parses them to integer paise for storage and formats balances as decimal INR strings in gRPC responses. Keep the public contract explicit about this unit.

## What is working well

- **Passwords:** Auth uses Argon2id rather than storing passwords directly.
- **Token storage:** refresh tokens are random; only their SHA-256 hashes are persisted. Rotation revokes the previous token and inserts its replacement in one database transaction.
- **JWT validation:** Auth signs with RS256; the gateway checks signing method, issuer, and expiration.
- **Wallet correctness:** balance-changing operations use database transactions and row locks; schema constraints prohibit negative balances; balances use integer paise rather than floating point.
- **Retry safety:** wallet operations check idempotency records, and the schema enforces a unique idempotency key.
- **Service identity:** Wallet gRPC requires a client certificate, validates it against a configured CA, and checks the expected gateway DNS identity.
- **Layering:** handlers, services, repositories, models, protobuf contracts, and generated clients have distinct responsibilities.
- **Test safety:** the wallet test helper insists on the dedicated database name `tradecore_wallet_test`, reducing the chance of tests running against a normal wallet database.

## Findings to address

### High priority

1. **Auth gRPC traffic is plaintext.** `services/api-gateway/internal/client/auth.go` uses `insecure.NewCredentials()`, while Auth listens on all interfaces at `:50051`. Registration passwords, access tokens, and refresh tokens can cross that connection. Add TLS/mTLS for Auth or restrict the listener to a private, loopback-only network for local development and enforce network policy in deployment.

2. **Refresh can revoke a token before the replacement response is ready.** `services/auth/internal/handler/grpc.go` rotates the refresh token first, then loads the user and signs a new access token. If either later step fails, the old token is already revoked and the client never receives the newly generated refresh token. Validate/load the user and prepare the access token before committing rotation, or make the entire refresh operation transactional.

3. **Concurrent duplicate registration may return an internal error.** `AuthService.Register` checks whether an email exists and then inserts (`services/auth/internal/service/auth_service.go`). The unique database constraint prevents duplicate accounts, but simultaneous requests can both pass the pre-check; the insert conflict currently falls through to the generic gRPC internal error path instead of `AlreadyExists`.

### Medium priority

4. **Concurrent retries of `ReserveFunds` are not cleanly idempotent.** It checks the idempotency key before acquiring the wallet row lock (`services/wallet/internal/service/wallet_service.go`). Two identical requests can both see no transaction; the unique key prevents a double balance change, but the losing request may return an internal error instead of the original successful result. Lock the wallet before checking the key or recheck after acquiring the lock, and map database uniqueness conflicts intentionally.

5. **Auth schema has two sources of truth.** The repository has `services/auth/migrations/001_create_users_table.up.sql`, but the service runs GORM `AutoMigrate` at startup. Prefer one versioned migration process so schema changes are reviewed, ordered, and repeatable in every environment.

6. **Wallet test setup requires explicit local configuration.** `services/wallet/internal/testing/database.go` expects a separately provisioned `tradecore_wallet_test` PostgreSQL database and `WALLET_TEST_DB_*` variables. Document how to create/configure it before recommending the test command.

7. **Wallet client deposits are unlimited simulated credit.** This may be right for a paper-trading sandbox, but it should be an explicit product rule. If balances are intended to be meaningful, restrict deposits to an admin/dev workflow or record an auditable simulation policy.

### Scope gaps against the product plan

- New wallets start at zero. There is no signup-to-wallet provisioning path and no ₹10,00,000 initial credit.
- No profile service or profile endpoints are present.
- Orders, market data, portfolio/P&L, watchlists, notifications, and WebSockets are not implemented.
- No deployment manifests, container setup, API collection, or root-level setup guide were found in the file inventory for this review.

## Suggested next steps

1. **Harden internal RPC:** add Auth gRPC TLS/mTLS and configurable service addresses; set deadlines for gateway-to-service calls.
2. **Fix Auth edge cases:** make refresh rotation failure-safe and map unique-email insert conflicts to `AlreadyExists`.
3. **Tighten wallet retry behavior:** make concurrent same-key reserve requests return the same successful result; add a concurrent idempotency test.
4. **Choose wallet onboarding semantics:** decide between zero balance and the planned ₹10,00,000; then make signup provisioning reliable and idempotent across Auth and Wallet.
5. **Unify migrations and setup docs:** use versioned migrations for Auth as well as Wallet; document PostgreSQL databases, JWT keys, wallet mTLS certificates, environment variables, and service startup order.
6. **Validate the current slice:** run Auth tests and Wallet tests against the dedicated test DB; exercise register → login → protected route → wallet balance → deposit retry → withdraw → reserve/release through the gateway.
7. **Build the next product slice:** implement Orders only after wallet reservation semantics are stable, then integrate Market Data and Portfolio updates.

## File map

- `services/auth/`: credentials, password hashing, JWTs, refresh-token rotation, Auth gRPC service.
- `services/api-gateway/`: HTTP routes, JWT middleware, Auth and Wallet gRPC clients, response mapping.
- `services/wallet/`: wallet domain, repository, service, gRPC handler, TLS config, schema migration, tests, and wallet notes.
- `services/*/proto/` and `services/*/gen/`: protobuf source contracts and generated Go code.
- `scripts/generate_keys.go`: generates the Auth JWT RSA key pair under `secrets/`.

## Review limits

This document reflects static code inspection and the repository file inventory on the review date. It does not claim runtime readiness, passing tests, load capacity, or production security. Run the project tests and end-to-end API flow before relying on those behaviors.
