# Phase 0: Shared Foundation (`main` Pre-Fork Baseline)

- **Branch**: `main` (must complete before creating Phase 1 worktrees)
- **Owned Paths**: `backend/go.mod`, `backend/go.sum`, `backend/internal/domain/`, `AGENTS.md`, and removal of legacy prototype files
- **References**: [DESIGN.md](../DESIGN.md), [PLAN.md](../PLAN.md)

## Goal

Establish a conflict-free baseline so that Streams 1–5 can execute concurrently in isolated `git worktree` branches without touching shared files (`go.mod`, legacy throwaway code, or shared types/interfaces).

---

## Tasks

- [xx] **Task 0.1 — Remove Throwaway Experimental Code**
  - Delete prototype files from earlier experiments while keeping repo tooling (`mise.toml`, `docker-compose.yml`, `contracts/lib/openzeppelin-contracts`):
    - `contracts/MatchingDonationCampaign.sol`
    - Existing `.go` files under `backend/internal/contracts/`, `backend/internal/eth/`, `backend/internal/server/`, and `backend/cmd/cascade-give/` (leave minimal package placeholders or remove until respective streams populate them)
    - `backend/bin/` artifacts and `scripts/campaign-scenario.sh`

- [x] **Task 0.2 — Pin Shared Go Dependencies**
  - Add `github.com/jackc/pgx/v5` (and `github.com/google/uuid` if used for IDs, or use Postgres `UUID` / `BIGSERIAL` consistently — use `UUID` strings across `domain`) in `backend/go.mod` and run `go mod tidy` so Phase 1 worktrees do not modify `go.mod` or `go.sum`.

- [ ] **Task 0.3 — Define Canonical Domain Types & Errors (`backend/internal/domain/`)**
  - Create `backend/internal/domain/models.go` with plain structs (using `common.Address`, `common.Hash`, `*big.Int`, `time.Time`):
    - `CampaignStatus`: `"in_progress"` | `"ended"`
    - `MatchingStatus`: `"in_progress"` | `"settled"`
    - `Organization`: `ID`, `Name`, `Mission`, `WalletAddress`, `PrivateKeyHex` (internal only, never JSON-serialized), `APITokenHash` (internal), `CreatedAt`
    - `Campaign`: `ID`, `OrgID`, `Name`, `Description`, `TokenAddress`, `BeneficiaryAddress`, `ContractAddress`, `NFTContractAddress`, `EndTime`, `Status`, `SeedBlock`, `LastScannedBlock`, `CreatedAt`
    - `Donation`: `ID`, `CampaignID`, `DonorAddress`, `Amount` (`*big.Int`), `BlockNumber`, `TxHash`, `LogIndex`
    - `MatchingDonor`: `ID`, `CampaignID`, `DonorAddress`, `CommittedAmount` (`*big.Int`), `Status`, `MatchedAmount` (`*big.Int`), `RefundedAmount` (`*big.Int`), `BlockNumber`, `TxHash`
    - `DonorImpactSummary`: `DonorAddress`, `TotalDonated` (`*big.Int`), `TotalMatchedUnlocked` (`*big.Int`), `OverallImpact` (`*big.Int`)
    - `ImpactNFT`: `ID`, `CampaignID`, `TokenID` (`*big.Int`), `DonorAddress`, `MatchingDonorAddress`, `ImpactAmount` (`*big.Int`), `TxHash`, `Burned`
    - `UnsignedTx`: `From`, `To`, `Nonce`, `GasLimit`, `GasPrice` (`*big.Int`), `Value` (`*big.Int`), `Data` (`[]byte`), `ChainID` (`*big.Int`), `Description`
  - Create `backend/internal/domain/errors.go` with sentinel errors mapped consistently across layers:
    - `ErrNotFound`, `ErrUnauthorized`, `ErrForbidden`, `ErrValidation`, `ErrConflict`, `ErrCampaignEnded`, `ErrContractNotFound`, `ErrExecutionReverted`

- [ ] **Task 0.4 — Define Cross-Stream Interfaces (`backend/internal/domain/interfaces.go`)**
  - `Store` interface (implemented by Stream 2 `internal/db`, consumed by Stream 4 `internal/monitor` & Stream 6A `internal/app`):
    - Organization CRUD & bearer token hash lookup
    - Campaign creation, single/list/search queries (filter by `org_id`, `status`, text `query`), status update, and `last_scanned_block` cursor update
    - Idempotent event persistence (`RecordDonation`, `RecordNewMatchingDonor`, `RecordMatchingSettlement`)
    - Queries for campaign donations (ordered by `block_number ASC, log_index ASC`), matching donors (all or unsettled), donor cascading impact summaries, and impact NFTs (create, list, mark burned)
  - `ContractCodec` interface (implemented by Stream 1 `internal/contracts`, consumed by Stream 4 & Stream 6A):
    - Pack deploy/call data for `Campaign` (`registerMatchingDonor`, `donate`, `endCampaign`, `settleMatchingDonation`, `impactNFT` getter) and `CampaignImpactNFT` (`mint`, `burn`)
    - Unpack `Campaign` logs (`Donation`, `NewMatchingDonor`, `CampaignEnded`, `MatchingDonationSettled`) and `CampaignImpactNFT` `ImpactMinted` log (to extract minted `tokenId`)
    - Decode custom Solidity revert data into human-readable `ErrExecutionReverted` errors
  - `Service` interface (implemented in Stream 6A `internal/app`, mocked and consumed by Stream 5 `internal/server`):
    - All HTTP-facing operations for Organizations, Public Discovery, and Unsigned Transaction generation

- [ ] **Task 0.5 — Update `AGENTS.md`**
  - Update `AGENTS.md` to reflect the finalized [DESIGN.md](../DESIGN.md) architecture (Postgres persistence, Organization DB keys + zero-gas EIP-155 signing, ERC-20 base-10 token amounts, bearer-token Org write auth, and package layout) so worktree agents follow current guardrails.

---

## Exit Criteria

- `go test ./...` passes in `backend/` with `internal/domain` compiling cleanly.
- No experimental throwaway code remains on `main`.
