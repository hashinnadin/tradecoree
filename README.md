# TradeCore

TradeCore is a Go-based paper-trading backend for Indian equities. It models orders, virtual INR balances, holdings, and service-to-service operations across separate backend services and PostgreSQL databases.

The repository contains working authentication, wallet, portfolio, API Gateway, and Trading Service code. The Matching Engine is present as an in-process library, while its production worker runtime and end-to-end execution pipeline are still under development. This project makes no production-readiness or throughput claim.

## Project overview

The API Gateway exposes REST endpoints and validates access tokens. It calls Auth, Wallet, and Trading over gRPC. Trading owns order state and durable operation records, and calls Wallet and Portfolio for reservations. Each of Auth, Wallet, Trading, and Portfolio has its own database configuration.

## Feature status

| Area | Status in the current source |
| --- | --- |
| Registration, login, Google login, email verification, profile and refresh-token flows | Implemented in Auth and exposed through Gateway routes |
| JWT verification and logout blacklist | Implemented in Gateway; Redis backs the blacklist |
| Virtual wallet balance, deposit, withdrawal and transaction history | Implemented and exposed through Gateway |
| Wallet reservation and release | Implemented as internal Wallet gRPC operations used by Trading; not exposed as public Gateway routes |
| Order create, retrieve, history, modify and cancel | Implemented in Trading and exposed through Gateway |
| LIMIT BUY cash reservation and LIMIT SELL share reservation | Implemented through durable Trading operations and Wallet/Portfolio gRPC calls |
| Order expiry and read-only order recovery | Implemented in Trading startup/background processing |
| Portfolio holdings and share reservations | Implemented in Portfolio gRPC and PostgreSQL code |
| In-memory order book and matching algorithms | Implemented as a Trading package and covered by focused unit tests |
| Durable matching commands, partition mapping/ownership and fenced execution persistence | Implemented as Trading persistence components |
| Matching worker runtime that consumes commands and applies matches | Not wired into Trading startup |
| End-to-end live matching and settlement from order submission | Not complete |
| Kafka event integration and an application WebSocket server | Not implemented in this repository |
| Price feed microservice | Not implemented; `websocket-test` is a separate Upstox feed test program |

## System architecture

```mermaid
flowchart LR
    Client[Client]
    Gateway[API Gateway\nGin REST :8080]
    Auth[Auth Service\ngRPC :50051]
    Wallet[Wallet Service\ngRPC :50052]
    Trading[Trading Service\ngRPC :50053]
    Portfolio[Portfolio Service\ngRPC :50054]
    Redis[(Redis)]
    AuthDB[(Auth PostgreSQL)]
    WalletDB[(Wallet PostgreSQL)]
    TradingDB[(Trading PostgreSQL)]
    PortfolioDB[(Portfolio PostgreSQL)]
    External[Google identity / SMTP]

    Client -->|REST and JWT| Gateway
    Gateway -->|gRPC; currently plaintext| Auth
    Gateway -->|mTLS| Wallet
    Gateway -->|mTLS| Trading
    Trading -->|mTLS; reservation operations| Wallet
    Trading -->|mTLS; share reservations| Portfolio
    Gateway --> Redis
    Auth --> Redis
    Auth --> AuthDB
    Wallet --> WalletDB
    Trading --> TradingDB
    Portfolio --> PortfolioDB
    Auth --> External
```

The Gateway-to-Auth link and the Gateway HTTP listener currently do not enable TLS in application code. Deployments need a trusted network and/or an external TLS-terminating ingress; see [Authentication and security](#authentication-and-security).

## Microservices

### API Gateway

- Gin HTTP server on port `8080`.
- Public authentication routes and JWT-protected profile, wallet, and order routes.
- Uses a reusable gRPC connection for Trading and Wallet.
- Verifies JWTs with the configured public key and checks the Redis logout blacklist.
- Uses mTLS for Gateway-to-Trading and Gateway-to-Wallet connections.

### Auth Service

- gRPC server on port `50051`.
- Registration, email OTP verification/resend, login, Google login, refresh, logout, profile, profile update, and password change RPCs.
- Uses PostgreSQL for user, Google identity, and refresh-token data; Redis for OTP state; and SMTP for verification email.
- Uses RSA-backed JWT configuration and Argon2id password hashing in the service code.
- Applies GORM `AutoMigrate` at startup rather than using the SQL migration runner used by the other database-backed services.
- Current Gateway-to-Auth gRPC transport is plaintext.

### Wallet Service

- gRPC server on port `50052`, configured to require and verify client certificates.
- Maintains virtual INR wallets and an append-oriented transaction ledger.
- Implements balance, deposit, withdrawal, transaction history, fund reserve/release, and fund settlement RPCs.
- Its authorization interceptor distinguishes Gateway and Trading client identities; Trading is intended for internal reservation/release RPCs.
- Uses its own PostgreSQL database and versioned SQL migrations.

### Trading Service

- mTLS-protected gRPC server on port `50053`.
- Owns orders, fills, order transitions, idempotency, order history, expiry, and recovery checks.
- Creates durable Wallet and Portfolio operations alongside order creation, then background workers call the relevant service and persist completion or compensation state.
- Contains durable matching-command and partition-ownership repositories, plus execution persistence that transactionally records a canonical execution, fills, order aggregates, and settlement intents.
- Uses its own PostgreSQL database and versioned SQL migrations.
- Startup loads matching-worker configuration, but does not initialize or start a Matching Engine command-processing worker. Durable matching commands are therefore not currently processed by an application matching runtime.

### Portfolio Service

- mTLS-protected gRPC server on port `50054`; its server requires a verified client certificate and checks the configured Trading client DNS identity.
- Stores holdings, share reservations, and holdings ledger records in its own PostgreSQL database.
- Exposes reserve/release shares and holding read RPCs.
- No execution-settlement RPC or Trading-driven holdings update flow is present in the Portfolio protobuf service today.

### Matching Engine package

The Matching Engine is an internal package under `services/trading/internal/matching`, not a separate microservice. Its engine keeps symbol-specific in-memory order books. The order book supports price ordering, FIFO order within a price level, partial and multiple matches, cancellation, and independent snapshots. Matching results use the resting order’s price in the current matching methods.

The package and durable persistence foundations exist, but Trading startup does not connect the engine to claimed matching commands and `ExecutionService.RecordMatch`. The in-memory books are not currently rebuilt from durable orders by a running matching worker. Treat this as library functionality, not a live matching service.

### WebSocket and price-feed code

There is no TradeCore WebSocket server or Price Feed service in the current source. `websocket-test/` is its own Go module: its program authenticates to Upstox with `UPSTOX_TOKEN`, opens an external market-data WebSocket, subscribes to a small fixed instrument list, and decodes protobuf feed messages. It is not wired into Gateway, Trading, or the application databases.

## Matching and order lifecycle

### Price-time priority

In-memory order books keep BUY price levels highest-first and SELL price levels lowest-first. Orders at a price level are linked in FIFO order. `MatchIncomingOrder` repeatedly matches the incoming order against the best crossing order on the opposite side, allows partial and multiple fills, and adds any unfilled remainder to its own book. Matching methods choose the resting order’s price.

These algorithms are unit-tested, but no running worker currently invokes them for production Trading orders. Do not infer throughput or scale capacity from the data structures; no 500,000-order benchmark is documented here.

### Persisted order flow

```mermaid
stateDiagram-v2
    [*] --> PENDING: accepted order
    PENDING --> RESERVED: successful reservation recorded
    PENDING --> REJECTED: reservation/business failure
    PENDING --> CANCELLED
    PENDING --> EXPIRED
    RESERVED --> OPEN: activation and matching command persisted
    RESERVED --> CANCELLED
    RESERVED --> EXPIRED
    OPEN --> PARTIALLY_FILLED: execution persistence
    OPEN --> FILLED: execution persistence
    OPEN --> CANCELLED
    OPEN --> EXPIRED
    PARTIALLY_FILLED --> PARTIALLY_FILLED: further persisted fill
    PARTIALLY_FILLED --> FILLED
    PARTIALLY_FILLED --> CANCELLED
    PARTIALLY_FILLED --> EXPIRED
```

Terminal states do not transition back to active states. New orders start as `PENDING`. LIMIT BUY orders enqueue a Wallet reservation; LIMIT SELL orders enqueue a Portfolio share reservation. Successful reservation completion can move the order through `RESERVED` to `OPEN` and create a durable matching command in the activation transaction. MARKET order matching/activation is not part of the active worker flow.

## Database architecture and migrations

The services use separate PostgreSQL connection settings:

| Service | Schema/data | Startup schema behavior |
| --- | --- | --- |
| Auth | Users, Google identities, refresh tokens | GORM `AutoMigrate` |
| Wallet | Wallets and transaction ledger | Embedded, versioned SQL migrations `001`–`003` |
| Trading | Orders, fills, operations, executions, commands, partition ownership | Embedded, versioned SQL migrations `001`–`009` |
| Portfolio | Holdings, reservations, holdings ledger | Embedded, versioned SQL migrations `001`–`002` |

Wallet, Trading, and Portfolio call their migration runner during service startup. There is no separate root migration CLI in the inspected source. Auth’s SQL migration files exist, but Auth startup uses GORM `AutoMigrate`.

Use a separate database and appropriately restricted database role for each service. Do not point local tests at a development or production database. Trading and Wallet/Portfolio integration tests use dedicated test configuration and may skip when it is absent.

## Authentication and security

- Gateway exposes authentication routes without JWT middleware; wallet, profile, and order routes use JWT middleware.
- Gateway extracts the authenticated user identity from its verified JWT and forwards it to internal gRPC handlers as metadata.
- Gateway-to-Trading uses mutual TLS. Trading requires a verified client certificate and checks the configured Gateway DNS identity.
- Gateway-to-Wallet and Trading-to-Wallet use TLS client identities; Wallet checks the client certificate and authorizes caller identity by RPC.
- Trading-to-Portfolio uses mTLS; Portfolio restricts the client identity to the configured Trading DNS SAN.
- Auth-to-Gateway gRPC currently uses plaintext credentials, and Auth starts a plain gRPC server. Auth’s PostgreSQL DSN also explicitly uses `sslmode=disable`. Use only on a trusted local network until transport and database TLS are configured.
- Gateway starts an HTTP listener, not an HTTPS listener. Put it behind a TLS-terminating ingress or add HTTPS before exposing it to untrusted networks.
- Never commit `.env` files, private keys, certificate bundles, tokens, or passwords. The `.gitignore` excludes environment files and common private-key/bundle extensions. Supply secrets through protected environment injection or a secret manager.

## Repository layout

```text
.
├── services/
│   ├── api-gateway/       # Gin routes, handlers, middleware, gRPC clients
│   ├── auth/              # Auth gRPC API, identity, JWT, email OTP
│   ├── wallet/            # Wallet gRPC API, ledger, migrations
│   ├── trading/           # Order service, gRPC API, matching library, migrations
│   └── portfolio/         # Holdings/reservation gRPC API and migrations
├── scripts/               # Local key-generation utility
├── frontent/              # Google authentication test page
├── websocket-test/        # Separate Upstox WebSocket test Go module
├── go.mod                 # Root Go module
└── README.md
```

Inside each service, `cmd/` contains the executable entry point; `internal/` contains service-specific config, handlers, models, repositories, and business logic; `proto/` contains protobuf definitions; `gen/` contains generated Go protobuf files. Services with SQL migrations keep them under `migrations/`.

## Prerequisites

- Go version compatible with the root `go.mod` (`go 1.27.1`).
- PostgreSQL and Redis for local service runs.
- The configured TLS certificates and CA files required by Gateway, Wallet, Trading, and Portfolio.
- SMTP credentials/configuration and a Google OAuth client ID for the Auth flows that use those integrations.
- `protoc` and Go protobuf plugins only if you intend to regenerate protobuf files; generated files are already in the repository.
- An Upstox API token only for the separate `websocket-test` program.

No Docker Compose or other container orchestration configuration is present in the repository.

## Environment configuration

Each executable calls `godotenv.Load` for a service-specific file in its current working directory and falls back to process environment variables. Start the commands below from the repository root if using `.env.*` files. Files should be local and untracked; do not paste real values into documentation or commit them.

### Core service variables

| Service | Environment variables read by source |
| --- | --- |
| Gateway | `JWT_PUBLIC_KEY_PATH`, `REDIS_ADDR`, `REDIS_PASSWORD`, `WALLET_SERVICE_ADDR`, `WALLET_TLS_CERT_FILE`, `WALLET_TLS_KEY_FILE`, `WALLET_TLS_CA_FILE`, `TRADING_GRPC_ADDRESS`, `TRADING_TLS_CERT_FILE`, `TRADING_TLS_KEY_FILE`, `TRADING_TLS_CA_FILE`, `TRADING_TLS_SERVER_NAME`, `TRADING_GRPC_DIAL_TIMEOUT`, `TRADING_GRPC_RPC_TIMEOUT` |
| Auth | `AUTH_DB_HOST`, `AUTH_DB_PORT`, `AUTH_DB_USER`, `AUTH_DB_PASSWORD`, `AUTH_DB_NAME`, `JWT_PRIVATE_KEY_PATH`, `JWT_PUBLIC_KEY_PATH`, `GOOGLE_CLIENT_ID`, `REDIS_ADDR`, `REDIS_PASSWORD`, `EMAIL_OTP_HMAC_KEY`, `EMAIL_OTP_TTL`, `EMAIL_OTP_RESEND_COOLDOWN`, `EMAIL_OTP_RESEND_WINDOW`, `EMAIL_OTP_MAX_ATTEMPTS`, `EMAIL_OTP_MAX_RESENDS_PER_WINDOW`, `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_TIMEOUT` |
| Wallet | `WALLET_DB_HOST`, `WALLET_DB_PORT`, `WALLET_DB_USER`, `WALLET_DB_PASSWORD`, `WALLET_DB_NAME`, `WALLET_DB_SSLMODE`, `WALLET_GRPC_PORT`, `WALLET_TLS_SERVER_CERT_FILE`, `WALLET_TLS_SERVER_KEY_FILE`, `WALLET_TLS_CLIENT_CA_FILE`, `WALLET_TLS_CLIENT_DNS_NAMES`, `WALLET_TLS_GATEWAY_CLIENT_DNS_NAME`, `WALLET_TLS_TRADING_CLIENT_DNS_NAME` |
| Trading | `TRADING_DB_HOST`, `TRADING_DB_PORT`, `TRADING_DB_USER`, `TRADING_DB_PASSWORD`, `TRADING_DB_NAME`, `TRADING_DB_SSLMODE`, `TRADING_GRPC_PORT`, `TRADING_TLS_SERVER_CERT_FILE`, `TRADING_TLS_SERVER_KEY_FILE`, `TRADING_TLS_CLIENT_CA_FILE`, `TRADING_TLS_CLIENT_DNS_NAME`, `TRADING_WALLET_GRPC_ADDRESS`, `TRADING_WALLET_TLS_CLIENT_CERT_FILE`, `TRADING_WALLET_TLS_CLIENT_KEY_FILE`, `TRADING_WALLET_TLS_SERVER_CA_FILE`, `TRADING_WALLET_TLS_SERVER_NAME`, `TRADING_PORTFOLIO_GRPC_ADDRESS`, `TRADING_PORTFOLIO_TLS_CLIENT_CERT_FILE`, `TRADING_PORTFOLIO_TLS_CLIENT_KEY_FILE`, `TRADING_PORTFOLIO_TLS_SERVER_CA_FILE`, `TRADING_PORTFOLIO_TLS_SERVER_NAME` |
| Portfolio | `PORTFOLIO_DB_HOST`, `PORTFOLIO_DB_PORT`, `PORTFOLIO_DB_USER`, `PORTFOLIO_DB_PASSWORD`, `PORTFOLIO_DB_NAME`, `PORTFOLIO_DB_SSLMODE`, `PORTFOLIO_GRPC_PORT`, `PORTFOLIO_TLS_SERVER_CERT_FILE`, `PORTFOLIO_TLS_SERVER_KEY_FILE`, `PORTFOLIO_TLS_CLIENT_CA_FILE`, `PORTFOLIO_TLS_TRADING_CLIENT_DNS_NAME` |

Trading also reads `TRADING_ORDER_EXPIRY_INTERVAL_SECONDS` and matching-worker configuration variables beginning with `TRADING_MATCHING_WORKER_`. Those settings are loaded and validated at startup; the matching worker runtime itself is not currently started. Wallet/Portfolio RPC timeout and operation-lease variables are `TRADING_WALLET_RPC_TIMEOUT_SECONDS`, `TRADING_WALLET_OPERATION_LEASE_SECONDS`, `TRADING_PORTFOLIO_RPC_TIMEOUT_SECONDS`, and `TRADING_PORTFOLIO_OPERATION_LEASE_SECONDS`.

Use placeholders in local configuration, for example:

```dotenv
TRADING_DB_HOST=localhost
TRADING_DB_PORT=5432
TRADING_DB_USER=<local_trading_db_user>
TRADING_DB_PASSWORD=<local_secret>
TRADING_DB_NAME=<dedicated_trading_database>
TRADING_DB_SSLMODE=<deployment_appropriate_mode>
```

The Auth gRPC client currently targets `localhost:50051` in code. Wallet defaults to `localhost:50052`, Trading to `localhost:50053`, and Portfolio to `localhost:50054`; the ports for the latter three servers can be overridden as shown above. TLS certificate paths and expected DNS identities must agree with the issued certificates and trusted CA.

## Installation and setup

1. Clone the repository and enter its root:

   ```sh
   git clone https://github.com/hashinnadin/tradecoree.git
   cd tradecoree
   ```

2. Start PostgreSQL and Redis. Create a separate database for Auth, Wallet, Trading, and Portfolio, then provide each service’s own database variables.
3. Prepare local `.env.api-gateway`, `.env.auth`, `.env.wallet`, `.env.trading`, and `.env.portfolio` files, or inject equivalent environment variables. Provide the mTLS certificates, private keys, CA files, and DNS identities required by each service.
4. For a local JWT key pair, the repository includes a utility that writes a private and public RSA key under the ignored `secrets/` directory:

   ```sh
   go run ./scripts/generate_keys.go
   ```

   Point Auth at the private and public key paths and Gateway at the public key path. Keep the private key out of Git and restrict filesystem access.

5. Start services in separate terminals from the repository root. Wallet, Portfolio, and Trading apply their SQL migrations at startup; Auth uses GORM `AutoMigrate`.

## Running services

Run each command from the repository root so the service-specific `.env` file can be found:

```sh
go run ./services/auth/cmd
go run ./services/wallet/cmd
go run ./services/portfolio/cmd
go run ./services/trading/cmd
go run ./services/api-gateway/cmd
```

Start PostgreSQL and Redis first, then Auth, Wallet, Portfolio, and Trading before the Gateway. The services fail startup when required database or TLS configuration is unavailable. Trading also requires its Wallet and Portfolio gRPC TLS client configuration. These commands start the current service binaries; they do not start a Matching Engine worker.

## REST routes currently registered by the Gateway

All order routes and the listed wallet/profile routes require a JWT. Authentication routes are public at the Gateway and perform their own request validation.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/health` | Gateway health response |
| `POST` | `/api/v1/auth/register` | Register |
| `POST` | `/api/v1/auth/verify-email` | Verify email OTP |
| `POST` | `/api/v1/auth/resend-email-otp` | Resend email OTP |
| `POST` | `/api/v1/auth/login` | Login |
| `POST` | `/api/v1/auth/google` | Google login |
| `POST` | `/api/v1/auth/refresh` | Refresh tokens |
| `POST` | `/api/v1/auth/logout` | Logout |
| `GET`, `PUT` | `/api/v1/auth/profile` | Read or update profile |
| `POST` | `/api/v1/auth/change-password` | Change password |
| `GET` | `/api/v1/wallet/balance` | Read wallet balance |
| `POST` | `/api/v1/wallet/deposit` | Add virtual funds |
| `POST` | `/api/v1/wallet/withdraw` | Withdraw virtual funds |
| `GET` | `/api/v1/wallet/transactions` | Wallet transaction history |
| `POST` | `/api/orders` | Create order |
| `GET` | `/api/orders` | Order history |
| `GET` | `/api/orders/:id` | Read order |
| `PATCH` | `/api/orders/:id` | Modify order |
| `DELETE` | `/api/orders/:id` | Cancel order |

Wallet reserve/release are internal gRPC operations; the Gateway does not register public REST routes for them. Portfolio is not directly exposed through Gateway routes in the current route table.

## Database migrations

There is no standalone migration command in the current source. Starting Wallet, Trading, or Portfolio invokes its embedded, versioned SQL migration runner against the configured database. Auth startup invokes GORM `AutoMigrate` for its models. Review the service migration files and back up data before applying schema changes in any shared environment.

## Tests

Run root-module unit and integration tests with:

```sh
go test ./...
```

Or focus on a service:

```sh
go test ./services/api-gateway/...
go test ./services/auth/...
go test ./services/wallet/...
go test ./services/portfolio/...
go test ./services/trading/...
```

Some PostgreSQL and Redis integration tests require their dedicated test database/service environment variables. Tests that lack required test configuration may skip; a skipped integration test is not evidence that the integration passed. The nested `websocket-test` module is separate from the root Go module and has no application integration with these services.

## Current limitations

- The in-memory matching engine is not wired to Trading’s durable matching-command queue in the Trading process startup. Orders can be created, reserved, and activated, but this repository does not yet provide a running end-to-end matching worker.
- Execution persistence and settlement-intent records exist, but there is no running matching/settlement pipeline connecting live book matches to Wallet settlement and Portfolio holdings updates.
- Portfolio exposes share reservation and holding reads; it does not expose execution settlement or a holdings update RPC.
- MARKET order execution and reservation policy are not connected to the Matching Engine runtime.
- No Kafka integration, application WebSocket hub/server, or Price Feed service is present.
- No benchmark evidence establishes a 500,000-order capacity target.
- The Gateway-to-Auth gRPC transport and Auth database connection need TLS hardening for untrusted networks; the Gateway HTTP listener expects an external TLS boundary if publicly exposed.
- Before publishing the repository, review tracked sample/request data such as `register.json` for credential fields and replace any real credential with a placeholder.

## Future improvements

1. Add TLS or mTLS to Gateway-to-Auth gRPC and TLS verification for Auth-to-PostgreSQL.
2. Wire the partition-owned matching worker runtime into Trading startup and restore active books before processing commands.
3. Connect durable match persistence to idempotent Wallet/Portfolio settlement workers and reconciliation.
4. Add an integrated Price Feed service and application WebSocket distribution path.
5. Add failure-injection, cross-service integration, restart-recovery, and load benchmarks before making reliability or capacity claims.

## License

No license file was present in the inspected repository. Add a license before redistributing the project or inviting external contributions.
