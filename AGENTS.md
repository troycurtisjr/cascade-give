# AGENTS.md

## Overview & Layout

`cascade-give` is an Ethereum-backed cascading matching-funds donation microservice (see [docs/DESIGN.md](docs/DESIGN.md) and [docs/PLAN.md](docs/PLAN.md)):
- `contracts/` — Solidity smart contracts (`CascadeGiveToken.sol`, `CampaignImpactNFT.sol`, `Campaign.sol`; `pragma solidity =0.8.38;`, Prague EVM target) and `contracts/lib/openzeppelin-contracts` git submodule (`v5.6.1`).
- `backend/` — Go module `github.com/troycurtisjr/cascade-give` (module root is `backend/`, **not** repo root):
  - `cmd/cascade-give/` — HTTP + background monitor microservice entrypoint, env config, DB migrations, structured `slog` logging, graceful shutdown.
  - `cmd/cgt-setup/` — Standalone config-driven CLI to deploy `CascadeGiveToken` (`CGT`) and mint balances to local Besu dev accounts.
  - `cmd/cascade-sim/` — Companion simulation CLI exercising end-to-end cascading donation scenarios via the HTTP API, offline EIP-155 signing, and direct Besu JSON-RPC broadcast.
  - `internal/domain/` — Canonical shared models (`UUID` strings, `common.Address`, `common.Hash`, `*big.Int`), sentinel errors, and cross-stream interfaces (`Store`, `ContractCodec`, `Service`).
  - `internal/contracts/` — `//go:generate solc-static` directives, `//go:embed` of gitignored `artifacts/`, `domain.ContractCodec` ABI packing/event unpacking, and custom-error revert decoding (no `abigen`).
  - `internal/db/` — Embedded SQL migrations and `pgx/v5` Postgres `domain.Store` implementation (`NUMERIC(78, 0)` exact `uint256` storage, idempotent event ingestion, and donor cascading impact rollups).
  - `internal/eth/` — Explicit raw JSON-RPC client (`RPCCaller`), Organization ECDSA key generation, per-address nonce-locked zero-gas EIP-155 offline signing + receipt polling, ERC-20 `allowance` checks, and `[approve, call]` / `[call]` unsigned transaction builders.
  - `internal/monitor/` — Background chain header/log poller (`last_scanned_block` cursor), pure chronological cascade attribution calculator, automated post-`endTime` campaign settlement, and Impact NFT minting orchestrator.
  - `internal/server/` — OpenAPI 3.0.3 specification (`openapi.yaml`), `//go:generate go tool oapi-codegen` `chi/v5` router & models (`openapi.gen.go`, gitignored), embedded Scalar dark-mode docs via `oaswrap/spec-ui/scalaremb` at `/ui` (`/ui/_assets/*`, `/openapi.json`, `/openapi.yaml`), Organization bearer-token auth middleware, strict JSON validation, and HTTP handlers decoupled via `domain.Service`.
  - `internal/app/` — Application coordinator wiring `contracts`, `db`, `eth`, and `monitor` to implement `domain.Service`.
- `configs/` & `scripts/` — Local `CGT` funding config and end-to-end demo scripts.
- `docker-compose.yml` — Local stack with single-node Hyperledger Besu QBFT dev chain (`:8545` HTTP / `:8546` WS, Chain ID `1337`, 2s blocks, Prague fork, `zeroBaseFee: true`, zero gas, 10 prefunded Hardhat/Anvil mnemonic accounts), Postgres, and `cascade-give`.

## Commands & Worktrees

Toolchain (Go `1.27.4` + `solc-static` `0.8.38`, plus `oapi-codegen` pinned as a `go.mod` `tool`) and tasks are pinned in `mise.toml`. Run from repo root:

```bash
git submodule update --init   # Initialize OpenZeppelin Contracts v5.6.1 submodule (run in each worktree compiling .sol)
mise run generate             # Compile Solidity contracts + generate OpenAPI server code via oapi-codegen
mise run test                 # Run `generate` + `go test ./...` in backend/ (no Besu node required)
mise run build                # Run `generate` + build backend/bin/cascade-give
mise run server               # Build and run the HTTP API server
docker compose up -d --wait   # Start local stack for manual/e2e testing (`docker compose down` wipes state)
```

- When invoking `go` or `solc-static` directly (e.g. `mise exec -- go test -C backend ./internal/server/...`), run `mise run generate` first after cloning or editing `.sol` or `openapi.yaml` files so gitignored generated files (`artifacts/`, `openapi.gen.go`) exist.
- **Worktree Path Ownership**: Parallel stream branches (`docs/tasks/*.md`) must **only** touch their declared **Owned Paths** (plus their own task file). Do not modify `backend/go.mod`, `backend/go.sum`, or `backend/internal/domain/` from a stream worktree unless explicitly coordinated on `main`.

## Architecture & Guardrails

- **Solidity & Artifacts (`contracts/`, `internal/contracts`)**:
  - Keep `pragma solidity =0.8.38;` in project contracts and `--evm-version prague` aligned across `contracts/`, `//go:generate`, Besu genesis, and in-memory EVM tests (OpenZeppelin `v5.6.1` mapped via `@openzeppelin/contracts/=lib/openzeppelin-contracts/contracts/`).
  - Pack/unpack calls, events, and custom errors via `go-ethereum/accounts/abi`, wrapping decoded custom errors with `domain.ErrExecutionReverted`.
- **Cascading Match & Impact Math**:
  - Each Matching Donor's commitment settles independently 1:1 against total campaign donations (`matched = min(commitment, totalDonated)`, `refunded = commitment - matched`).
  - Chronological attribution walks donations in `(block_number ASC, log_index ASC)` order and aggregates per `(donor, matchingDonor)` to mint a single `CampaignImpactNFT` with `impactAmount = matchedSlice` (strictly unlocked matching funds, never double-counting the donor's own contribution). Off-chain overall cascading impact per donor is `totalDonated + sum(nonBurnedImpactNFTs)`.
- **Postgres Persistence (`internal/db`)**:
  - Store all ERC-20 `uint256` amounts and NFT `token_id` values as `NUMERIC(78, 0)` converted via base-10 strings to `*big.Int` (never float or `int64`).
  - Make chain event ingestion idempotent (`ON CONFLICT ... DO NOTHING`) so rescanning blocks never duplicates rows.
  - Never serialize `Organization.PrivateKeyHex` or `Organization.APITokenHash` in JSON responses (plaintext `api_token` is returned once on `POST /organizations` signup; store only its SHA-256 hash).
- **RPC, Organization Keys & Nonce Locking (`internal/eth`)**:
  - Use `RPCCaller` (`CallContext`) with explicit JSON-RPC calls rather than `ethclient.Client`.
  - Organization keys are generated via `crypto.GenerateKey()` and persisted in Postgres; sign `types.LegacyTx` with `GasPrice = 0` (zero-gas Besu allows newly created Org accounts with `0 ETH` to deploy and transact immediately) using `types.NewEIP155Signer(chainID)` and RLP-encoding raw transactions.
  - Hold a **per-address mutex** from pending nonce lookup (`eth_getTransactionCount(addr, "pending")`) through `eth_sendRawTransaction`, and **release the mutex before** polling `eth_getTransactionReceipt`.
  - Verify deployed code via `eth_getCode` (`domain.ErrContractNotFound`) before calling/transacting with contract addresses; classify RPC/EVM reverts into `domain.ErrExecutionReverted`.
  - Unsigned donor/matching-donor transaction builders check `ERC20.allowance(from, campaign)` and return `[ERC20.approve, call]` with sequential nonces when insufficient, or `[call]` when sufficient.
- **HTTP, OpenAPI & Auth Conventions (`internal/server`)**:
  - Define all HTTP routes, parameters, security requirements, and request/response schemas in `backend/internal/server/openapi.yaml` (OpenAPI `3.0.3`), generating `openapi.gen.go` via `oapi-codegen` (`oapi-codegen.yaml`). Offline-embedded Scalar API docs (`oaswrap/spec-ui/scalaremb`) are served at `GET /ui` (with embedded assets under `/ui/_assets/*`) alongside `GET /openapi.json` and `GET /openapi.yaml`.
  - Authenticate Organization write routes (`security: [{ BearerAuth: [] }]` in `openapi.yaml`: `POST /organizations/{orgID}/campaigns`, `POST .../nfts/{tokenID}/burn`) via `Authorization: Bearer <token>`, returning `401` (`domain.ErrUnauthorized`) on missing/invalid tokens and `403` (`domain.ErrForbidden`) when the token belongs to a different organization. Discovery, documentation, and unsigned-tx routes are public.
  - Represent all ERC-20 token amounts and `uint256` integers in JSON requests/responses as **base-10 integer strings** (`*big.Int` internally; request amounts must be strictly positive), and campaign `end_time` as an RFC3339 `date-time` string.
  - Enforce strict JSON request decoding: `64 KiB` body limit (`http.MaxBytesReader`), `DisallowUnknownFields()`, and single JSON object check.
  - Error status mapping: `400` `domain.ErrValidation` / malformed JSON, `401` `domain.ErrUnauthorized`, `403` `domain.ErrForbidden`, `404` `domain.ErrNotFound` or `domain.ErrContractNotFound`, `409` `domain.ErrConflict`, `422` `domain.ErrCampaignEnded` or `domain.ErrExecutionReverted`, `504` context timeout/cancel, `502` upstream RPC/DB errors, `503` nil service dependency.
- **Testing Patterns** (black-box `package <name>_test`, self-contained without external Besu nodes):
  - `internal/contracts`: Execute compiled bytecode directly in an in-memory `go-ethereum` EVM (`core/vm/runtime` + `core/state.StateDB`, Prague fork) to test `CGT`, `Campaign`, and `CampaignImpactNFT` lifecycles and custom error reverts.
  - `internal/db`: Unit tests for `*big.Int` numeric conversion + Postgres integration tests gated on `TEST_DATABASE_URL`.
  - `internal/eth`: Mock `RPCCaller` RLP-decoding raw signed transactions to verify EIP-155 signatures, `GasPrice == 0`, concurrent nonce serialization, receipt polling, `[approve, call]` unsigned tx building, and revert classification.
  - `internal/monitor`: Fast deterministic tests with in-memory `domain` mocks covering cascade attribution math, batched log scanning, post-`endTime` settlement, and idempotent NFT minting.
  - `internal/server`: `httptest` with mock `domain.Service` verifying OpenAPI 3.0 spec validity, embedded Scalar `/ui` rendering, routes, bearer auth, strict JSON validation, RFC3339 `end_time`, `uint256` string formatting, and error status codes.
