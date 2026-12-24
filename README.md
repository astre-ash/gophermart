# Gophermart

An HTTP service for user registration, accepting order numbers, interacting with an external loyalty points calculation service (`accrual`), and managing bonus balances.

## Requirements

* **Go** 1.27+
* **Docker** and **Docker Compose** (for running PostgreSQL)
* **Make** (optional, for running preset commands)

## Configuration

The service is configured via command-line flags or environment variables (priority: CLI flags > environment variables > defaults):

| Flag | Environment Variable | Description | Default |
| :--- | :--- | :--- | :--- |
| `-a` | `RUN_ADDRESS` | HTTP server listen address and port | `:8080` |
| `-d` | `DATABASE_URI` | PostgreSQL connection string (required) | — |
| `-r` | `ACCRUAL_SYSTEM_ADDRESS` | Base URL of the external accrual service | — |
| — | `LOG_LEVEL` | Logging level (`debug`, `info`, `warn`, `error`) | `info` |
| — | `JWT_SECRET` | Secret key for signing JWT tokens (required) | — |
| — | `TOKEN_TTL` | Authentication token lifetime | `24h` |
| — | `ACCRUAL_POLL_INTERVAL` | Polling interval for the order queue in `accrual` | `1s` |
| — | `ACCRUAL_WORKERS` | Number of concurrent polling workers | `5` |

## Running Locally

### Using Makefile (Recommended)

1. Start the database and run the server with a single command:

   ```bash
   make dev
   ```

2. In a second terminal, start the `accrual` calculation service (if needed):

   ```bash
   make run-accrual
   ```

### Manually

1. Start the PostgreSQL container:

   ```bash
   docker compose up -d --wait postgres
   ```

2. Start the accrual service (if needed):

   ```bash
   ./cmd/accrual/accrual_linux_amd64 -a :8081
   ```

3. Start the Gophermart service:

   ```bash
   go run ./cmd/gophermart \
     -a :8080 \
     -d "postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable" \
     -r "http://localhost:8081"
   ```

## Testing

* **Unit tests only** (with race detector and coverage reporting):

  ```bash
  make test-unit
  # or directly:
  go test -race ./...
  ```

* **Full test run** (unit + PostgreSQL integration tests + E2E):

  ```bash
  make test-integration
  # or directly:
  TEST_DATABASE_URI="postgres://gophermart:gophermart@localhost:5432/gophermart?sslmode=disable" \
    go test -race -cover ./...
  ```

* **HTML test coverage report** (after running tests):

  ```bash
  make test-cover
  ```

## Useful Commands

* `make build` — build the server binary into the `bin/` directory
* `make env-up` / `make env-down` — start or stop the PostgreSQL container
* `make clean` — remove build artifacts (`bin/`) and coverage report files