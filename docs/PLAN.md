# Cascade Give — Implementation Plan

This plan breaks the [DESIGN.md](DESIGN.md) specification into independent workstreams designed for **parallel execution in separate `git worktree` branches**, followed by clean integration.

To avoid cross-branch merge conflicts on shared files (`go.mod`, legacy throwaway files, shared interfaces, and task checklists), execution is organized into **three phases**, and each stream tracks its own detailed tasks in a dedicated file under `docs/tasks/`.

---

## Execution Architecture

```
                     ┌──────────────────────────────────────┐
                     │   Phase 0: Shared Foundation (main)  │
                     │   docs/tasks/00-foundation.md        │
                     └──────────────────┬───────────────────┘
                                        │
        ┌───────────────┬───────────────┼───────────────┬───────────────┐
        ▼               ▼               ▼               ▼               ▼
┌──────────────┐┌──────────────┐┌──────────────┐┌──────────────┐┌──────────────┐
│  Stream 1    ││  Stream 2    ││  Stream 3    ││  Stream 4    ││  Stream 5    │
│  Contracts   ││  Postgres DB ││  ETH Engine  ││  Monitor     ││  HTTP API    │
│  01-contracts││02-persistence││ 03-eth-engine││  04-monitor  ││  05-http-api │
└──────┬───────┘└──────┬───────┘└──────┬───────┘└──────┬───────┘└──────┬───────┘
       └───────────────┴───────────────┼───────────────┴───────────────┘
                                       ▼
                        (Merge Phase 1 streams to main)
                                       │
                         ┌─────────────┴─────────────┐
                         ▼                           ▼
              ┌─────────────────────┐     ┌─────────────────────┐
              │     Stream 6A       │     │     Stream 6B       │
              │  Service & Docker   │     │  CGT Setup & Sim    │
              │06a-integration-stack│     │   06b-dev-tooling   │
              └──────────┬──────────┘     └──────────┬──────────┘
                         └─────────────┬─────────────┘
                                       ▼
                        (Final merge & E2E verification)
```

---

## Worktree & Branch Conventions

1. **Complete Phase 0 on `main` first**: Phase 0 removes experimental throwaway code, pins dependencies in `backend/go.mod`, updates `AGENTS.md`, and creates `backend/internal/domain/` so parallel worktrees never collide on shared files.
2. **Strict Path Ownership**: Each stream may **only** create/modify files within its owned paths (plus its own task file under `docs/tasks/`). Do not modify `backend/go.mod`, `backend/internal/domain/`, or another stream's package inside a Phase 1 worktree without coordinating on `main`.
3. **Self-Contained Verification**: Every Phase 1 stream must pass `go test` within its owned package(s) without requiring other unmerged Phase 1 streams.

---

## Stream Index

| Phase | Stream | Branch Suggestion | Owned Paths | Task File |
| :--- | :--- | :--- | :--- | :--- |
| **Phase 0** | **Foundation** | `main` (pre-fork) | `backend/go.mod`, `backend/internal/domain/`, `AGENTS.md`, legacy cleanup | [00-foundation.md](tasks/00-foundation.md) |
| **Phase 1** | **Stream 1: Smart Contracts & ABI Codec** | `stream/1-contracts` | `contracts/`, `backend/internal/contracts/` | [01-contracts.md](tasks/01-contracts.md) |
| **Phase 1** | **Stream 2: Postgres Persistence** | `stream/2-persistence` | `backend/internal/db/` | [02-persistence.md](tasks/02-persistence.md) |
| **Phase 1** | **Stream 3: Ethereum RPC & Signing Engine** | `stream/3-eth-engine` | `backend/internal/eth/` | [03-eth-engine.md](tasks/03-eth-engine.md) |
| **Phase 1** | **Stream 4: Chain Monitor & Cascade Engine** | `stream/4-monitor` | `backend/internal/monitor/` | [04-monitor.md](tasks/04-monitor.md) |
| **Phase 1** | **Stream 5: HTTP API & Auth Layer** | `stream/5-http-api` | `backend/internal/server/` | [05-http-api.md](tasks/05-http-api.md) |
| **Phase 2** | **Stream 6A: Microservice Wiring & Stack** | `stream/6a-integration` | `backend/cmd/cascade-give/`, `backend/internal/app/`, `Dockerfile`, `docker-compose.yml`, `mise.toml` | [06a-integration-stack.md](tasks/06a-integration-stack.md) |
| **Phase 2** | **Stream 6B: CGT Setup & Simulation CLI** | `stream/6b-dev-tooling` | `backend/cmd/cgt-setup/`, `backend/cmd/cascade-sim/`, `configs/`, `scripts/` | [06b-dev-tooling.md](tasks/06b-dev-tooling.md) |

---

## High-Level Phase Summaries

### Phase 0 — Shared Foundation
Establishes a clean baseline before branching worktrees: deletes experimental prototype code, adds `pgx/v5` to `backend/go.mod`, updates `AGENTS.md` to match [DESIGN.md](DESIGN.md), and defines canonical domain structs, errors, and cross-layer interfaces in `backend/internal/domain/`.

### Phase 1 — Parallel Core Streams
- **Stream 1 (Contracts)**: Implements `CascadeGiveToken.sol` (`CGT`), `CampaignImpactNFT.sol`, and `Campaign.sol` targeting Solidity `0.8.38` (Prague), embeds compiled artifacts via `go:generate`, exposes strongly typed ABI pack/unpack/revert-decode helpers, and tests full lifecycles in an in-memory `go-ethereum` EVM.
- **Stream 2 (Persistence)**: Implements embedded Postgres schema migrations and `pgx` repositories for organizations, campaigns, scan cursors, donations, matching commitments, impact NFTs, and off-chain donor cascading impact rollups (`donated + sum(impactNFTs)`).
- **Stream 3 (ETH Engine)**: Implements raw JSON-RPC calls (`RPCCaller`), key generation, per-account nonce locking with zero-gas EIP-155 offline signing and receipt polling, ERC-20 `allowance` checks, and the `[approve, call]` / `[call]` unsigned transaction builder.
- **Stream 4 (Monitor)**: Implements the pure chronological cascade attribution algorithm (`impactAmount = matchedSlice`, aggregated per `(donor, matchingDonor)`), batched per-campaign event log ingestion, automated post-`endTime` campaign settlement (`settleMatchingDonation` / `endCampaign`), and Impact NFT minting orchestration.
- **Stream 5 (HTTP API)**: Implements the `chi/v5` router, Organization bearer-token auth middleware, Organization management endpoints (signup, list/create campaigns, burn NFT), public discovery endpoints, and unsigned transaction endpoints.

### Phase 2 — Integration & Dev Tooling
- **Stream 6A (Service & Stack)**: Implements `backend/internal/app/` to glue Streams 1–5 together, wires `cmd/cascade-give` with config and graceful shutdown, adds `Dockerfile`, and configures Postgres + `cascade-give` alongside Besu in `docker-compose.yml`.
- **Stream 6B (CGT Setup & Simulation CLI)**: Implements the standalone config-driven `cgt-setup` binary to deploy `CGT` and fund Besu dev accounts, plus the `cascade-sim` CLI to run full multi-donor, multi-matching-donor end-to-end cascade scenarios against the stack.
