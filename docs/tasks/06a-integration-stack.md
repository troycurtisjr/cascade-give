# Stream 6A: Microservice Wiring & Container Stack

- **Branch**: `stream/6a-integration`
- **Depends On**: Merge of Streams [1](01-contracts.md), [2](02-persistence.md), [3](03-eth-engine.md), [4](04-monitor.md), and [5](05-http-api.md) into `main`
- **Owned Paths**: `backend/internal/app/`, `backend/cmd/cascade-give/`, `Dockerfile`, `docker-compose.yml`, `mise.toml`
- **References**: [DESIGN.md](../DESIGN.md#microservice), [PLAN.md](../PLAN.md)

## Goal

Wire all Phase 1 packages into a cohesive `domain.Service` implementation and microservice binary (`cascade-give`), containerize the service, and orchestrate Besu + Postgres + Cascade Give via Docker Compose.

---

## Tasks

- [x] **Task 6A.1 — Application Coordinator (`backend/internal/app/`)**
  - Implement `domain.Service` and the chain adapter required by `internal/monitor`, bridging `contracts`, `eth`, and `db`:
    - **Org Signup**: generate Ethereum keypair (`eth.GenerateAccount`), generate cryptographically random bearer token (`crypto/rand`), store SHA-256 token hash + keypair in `db`, return plaintext token once.
    - **Org Auth**: SHA-256 hash incoming bearer token and resolve via `db.GetOrganizationByTokenHash`.
    - **Create Campaign**: validate `endTime` is in the future and `token` contract is deployed on-chain; pack `Campaign` constructor via `contracts`; sign & deploy with Org's key via `eth`; read deployed `impactNFT()` address via `eth.CallContract`; persist `domain.Campaign` (with `SeedBlock = deployReceipt.BlockNumber`, `LastScannedBlock = deployReceipt.BlockNumber - 1`) in `db`.
    - **Burn Impact NFT**: verify NFT belongs to `{campaignID}` and isn't already burned; pack `CampaignImpactNFT.burn(tokenID)` via `contracts`; sign & send with Org's key via `eth`; mark burned in `db`.
    - **Unsigned Tx Builders**: verify campaign is `in_progress` and before `endTime`; pack `donate(amount)` or `registerMatchingDonor(amount)` via `contracts`; delegate to `eth.BuildTokenCallTxs` to return `[approve, call]` or `[call]`.
  - Write unit/integration glue tests in `backend/internal/app/app_test.go`.

- [x] **Task 6A.2 — Microservice Entrypoint (`backend/cmd/cascade-give/`)**
  - Configure via environment variables with sensible local defaults:
    - `DATABASE_URL` (default local Postgres URL)
    - `RPC_URL` (default `http://localhost:8545`)
    - `LISTEN_ADDR` (default `:8080`)
    - `POLL_INTERVAL` (default `2s`)
    - `LOG_BATCH_SIZE` (default `500`)
  - On startup: connect `pgxpool`, run `db.Migrate`, connect JSON-RPC client, start `monitor.Run(ctx)` in a managed goroutine, and serve `server.NewHandler` with structured `slog` logging and graceful `SIGINT`/`SIGTERM` shutdown.

- [x] **Task 6A.3 — Dockerfile, Docker Compose & `mise.toml` Tasks**
  - Create a multi-stage `Dockerfile` building `cascade-give` (using pre-generated embedded contract artifacts or `solc` stage).
  - Update `docker-compose.yml` to run:
    - `besu` (`:8545` HTTP / `:8546` WS, zero-gas Prague QBFT dev chain)
    - `postgres` (`postgres:17-alpine`, `:5432`, healthcheck)
    - `cascade-give` (`:8080`, `depends_on` healthy `besu` and `postgres`)
  - Update `mise.toml` tasks (`generate`, `build`, `test`, `server`, plus convenience tasks for `cgt-setup` and `sim` once Stream 6B merges) so both local binary and Docker workflows are effortless.

---

## Exit Criteria

- `mise run build` and `mise run test` succeed across the entire `backend/` module.
- `docker compose up -d --wait` brings up `besu`, `postgres`, and `cascade-give` healthy on `:8080/healthz`.
