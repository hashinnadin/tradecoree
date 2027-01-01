Wallet Service --- TradeCore

1. Overview

The Wallet Service manages virtual money for the TradeCore paper-trading
platform. It owns wallet balances and wallet transactions. The API
Gateway communicates with this service over gRPC, and the Wallet Service
uses PostgreSQL through GORM for persistence.

This is a paper-trading wallet. It represents simulated funds, not real
bank deposits or withdrawals.

2. Responsibilities

Create a wallet for a user.

Retrieve a user's wallet balance.

Add virtual funds (deposit).

Withdraw virtual funds.

Reserve available funds for a future trade/order.

Release reserved funds when they are no longer needed.

Return transaction history.

Prevent duplicate money operations with idempotency keys.

Keep balance and transaction changes consistent using database
transactions.

Return typed errors that the gRPC handler maps to gRPC status codes.

3. High-level request flow

Client / Postman
      |
      | HTTP request + access token
      v
API Gateway
      |
      | JWT middleware validates the token
      | Gateway obtains the authenticated user ID
      v
Wallet gRPC Client
      |
      | gRPC request
      v
Wallet gRPC Handler
      |
      v
Wallet Service
      |
      v
Wallet Repository
      |
      v
PostgreSQL

The client sends HTTP requests to the API Gateway. The gateway calls the
Wallet Service internally using gRPC. The Wallet Service accesses the
database through its repository layer.

4. Main operations

Create Wallet

Creates a wallet for a user. The wallet starts with the configured
currency (currently intended as INR) and zero balances.

Get Balance

Retrieves the wallet balance for the authenticated user. The service
validates the user ID and asks the repository to find or create the
wallet, according to the current implementation.

Add Funds

Adds virtual funds to the user's wallet. The operation validates the
request, records the transaction, and uses idempotency handling to avoid
applying the same request twice.

Withdraw Funds

Removes virtual funds from the available balance. A withdrawal should
fail if the available balance is insufficient.

Get Transaction History

Returns wallet transactions for the user. Check the gateway handler and
proto definitions for the exact request fields and pagination defaults.

Reserve Funds

Moves funds into a reserved state so they cannot be spent by another
operation while an order is pending.

Release Funds

Releases previously reserved funds back to the available balance when
the reservation is no longer required.

Order execution and final capture/debit are separate future work and
should be connected when the Order/Trading service is implemented.

5. Idempotency

Idempotency prevents the same money request from being applied more than
once.

Example: - A deposit request for ₹500 is sent with key
deposit-abc123. - The service processes it once. - If the same request
is retried with the same key, it must not add another ₹500. - Reusing
the same key for a different request should be rejected.

For financial operations, the balance update, transaction record, and
idempotency record should be committed atomically. The database should
enforce uniqueness for the idempotency key in the appropriate scope. The
exact key scope and persisted fields should be confirmed from the
current schema and repository code.

6. Error mapping

The Wallet Service maps known domain errors to gRPC status codes. The
gateway then maps those statuses to HTTP responses.

Situation               gRPC status                Typical HTTP response at
gateway

Invalid input           InvalidArgument                               400

Wallet not found        NotFound                                      404

Duplicate/idempotency   AlreadyExists                                 409
conflict

Insufficient funds or   FailedPrecondition                            412
invalid reservation
state

Balance overflow        OutOfRange             Depends on gateway mapping

The exact public response can depend on the API Gateway's centralized
error handler.

7. Database and migrations

The Wallet Service stores wallet and transaction data in PostgreSQL.
GORM is used by the application to interact with the database.

The service has migration files under services/wallet/infrastructure/postgres/migrations/. The
migration runner applies the wallet schema at startup and records which
migration has been applied. The test database setup uses the same
migration runner.

When changing the schema: 1. Add or update a migration. 2. Make sure it
is safe to apply to a fresh database. 3. Update models and repository
queries as required. 4. Run the Wallet Service tests.

8. Important implementation concepts

Service layer: business rules for balances, deposits,
withdrawals, reservations, and releases.

Repository layer: database reads and writes.

gRPC handler: receives RPC requests, calls the service, and
translates results/errors into protobuf responses/statuses.

Database transaction: keeps related database changes together.

Row locking: helps prevent concurrent requests from incorrectly
updating the same wallet balance.

Idempotency: protects against duplicate retries.

Authenticated user ID: the gateway should derive this from the
validated access token rather than trusting a user ID supplied
freely by the client.

9. Project structure

services/wallet/
├── cmd/
│   └── main.go
├── gen/
│   └── wallet/v1/
│       ├── wallet.pb.go
│       └── wallet_grpc.pb.go
├── internal/
│   ├── config/
│   │   └── database.go
│   ├── handler/
│   │   ├── money.go
│   │   ├── wallet_handler.go
│   │   └── wallet_handler_test.go
│   ├── model/
│   │   ├── errors.go
│   │   ├── transaction.go
│   │   └── wallet.go
│   ├── repository/
│   │   ├── transaction_repository.go
│   │   └── wallet_repository.go
│   ├── service/
│   │   ├── wallet_service.go
│   │   └── wallet_service_test.go
│   └── testing/
│       └── database.go
├── migrations/
├── proto/
│   └── wallet.proto
└── README.md

10. Running tests

From the repository root, run:

go test ./services/wallet/...

The project previously passed this test command after the migration and
typed-error changes. Run it again after making new changes.

11. Testing through Postman

Postman sends requests to the API Gateway, not directly to the Wallet
Service's gRPC port.

Typical test sequence: 1. Register or log in through the Auth API. 2.
Save the access token in the Postman environment. 3. Call a protected
wallet endpoint with Authorization: Bearer {{access_token}}. 4. Check
the balance. 5. Deposit a small virtual amount. 6. Repeat the same
deposit using the same idempotency key and confirm the balance is not
increased twice. 7. Try a withdrawal that is within the available
balance. 8. Try a withdrawal that exceeds the available balance and
confirm it fails. 9. Check transaction history. 10. Test reserve and
release operations.

Use the actual route paths, JSON fields, and idempotency header/body
format defined in the current API Gateway handlers and protobuf
definitions; they are not listed here because they should match the code
exactly.

12. Wallet gRPC mutual TLS

The Wallet Service requires TLS client certificates on its gRPC listener.
The API Gateway must present a client certificate, and the Wallet Service
checks that the certificate is signed by its configured client CA and has
the configured DNS identity.

Configure the Wallet Service with:

- Store Wallet Service settings in the repository-root `.env.wallet` file.

- `WALLET_TLS_SERVER_CERT_FILE`: wallet server certificate PEM file.
- `WALLET_TLS_SERVER_KEY_FILE`: wallet server private key PEM file.
- `WALLET_TLS_CLIENT_CA_FILE`: CA PEM file trusted to issue gateway client
  certificates.
- `WALLET_TLS_CLIENT_DNS_NAME`: expected DNS SAN in the gateway client
  certificate (for example, `api-gateway`).

Configure the API Gateway with:

- Store API Gateway settings in the repository-root `.env.api-gateway` file.

- `WALLET_SERVICE_ADDR`: wallet gRPC address; defaults to
  `localhost:50052`. In Kubernetes, use the wallet Service DNS name and
  port.
- `WALLET_TLS_CERT_FILE`: gateway client certificate PEM file.
- `WALLET_TLS_KEY_FILE`: gateway client private key PEM file.
- `WALLET_TLS_CA_FILE`: CA PEM file trusted to issue the wallet server
  certificate.

Keep private keys secret and provision these files securely. The wallet
listener and gateway client fail to start if their required TLS settings
are missing or invalid.

13. Security notes / pending considerations

The gateway should validate the access token before forwarding a
user ID to the Wallet Service.

The Wallet Service accepts user ID metadata only over an authenticated
gateway mTLS connection. Keep its gRPC port private and restrict network
access to the API Gateway as defense in depth.

Do not log access tokens, refresh tokens, passwords, or other
secrets.

Do not use floating-point arithmetic for precise financial amounts
unless the implementation deliberately accounts for rounding. Prefer
integer minor units or a decimal representation where appropriate.

14. Current scope

The Wallet Service currently focuses on virtual wallet operations:
balance lookup, adding funds, withdrawing funds, transaction history,
reserving funds, and releasing funds. Final capture/debit after a stock
order executes should be integrated with the future Order/Trading
workflow.

Note: This README describes the architecture and behavior known from
the current project context. Confirm exact environment variable names,
gRPC port, proto RPC names, HTTP routes, request fields, and idempotency
key format against the source code before publishing this README as the
definitive API reference.
