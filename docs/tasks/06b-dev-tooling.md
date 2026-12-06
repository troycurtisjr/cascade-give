# Stream 6B: CGT Token Setup & Simulation CLI

- **Branch**: `stream/6b-dev-tooling`
- **Depends On**: Merge of Streams [1](01-contracts.md)–[5](05-http-api.md) into `main` (can run in parallel with [Stream 6A](06a-integration-stack.md), then run E2E check once 6A merges)
- **Owned Paths**: `backend/cmd/cgt-setup/`, `backend/cmd/cascade-sim/`, `configs/`, `scripts/`
- **References**: [DESIGN.md](../DESIGN.md#dev-setup--simulation), [PLAN.md](../PLAN.md)

## Goal

Build the standalone configuration-driven executable (`cgt-setup`) to deploy the "Cascade Give Token" (`CGT`) and fund Besu dev accounts, plus the companion simulation CLI (`cascade-sim`) to exercise complete end-to-end cascading donation workflows against the running microservice and Besu RPC.

---

## Tasks

- [ ] **Task 6B.1 — Standalone `cgt-setup` Executable & Sample Config**
  - Create `configs/cgt-dev.json` specifying:
    - `rpc_url` (e.g., `http://localhost:8545`)
    - Deployer account (index or address/derivation from the standard Besu genesis mnemonic `"test test test test test test test test test test test junk"`)
    - List of target accounts (by dev account index `0..9` or explicit `0x` address) and initial `CGT` amounts to mint
    - Optional output file path (e.g., `.cgt-address` or JSON summary) for easy consumption in scripts/demos
  - Implement `backend/cmd/cgt-setup/main.go`:
    - Reads the config file, derives the deployer key from the Besu dev mnemonic (BIP-44 `m/44'/60'/0'/0/{index}` or configured key), deploys `CascadeGiveToken` ("Cascade Give Token" / "CGT") using `internal/contracts` + `internal/eth`, mints configured token balances to each target account, verifies balances via `balanceOf`, and prints a clear summary including the deployed `CGT` contract address.

- [ ] **Task 6B.2 — Companion Simulation CLI (`backend/cmd/cascade-sim/`)**
  - Implement `backend/cmd/cascade-sim/main.go` supporting both individual action subcommands and an automated `demo` scenario subcommand:
    - Derive donor / matching-donor keys from the Besu genesis dev accounts.
    - Sign any `[]UnsignedTx` response returned by the microservice offline using `types.NewEIP155Signer(chainID)` and broadcast each raw signed transaction directly to Besu's JSON-RPC (`eth_sendRawTransaction`), waiting for receipts.
    - Full `demo` scenario flow:
      1. Sign up a Fundraising Organization (`POST /organizations`) and capture its `api_token`.
      2. Deploy a short-lived Campaign (`POST /organizations/{orgID}/campaigns`, e.g., `endTime = now + 12s`, explicit `beneficiary` and `CGT` `token` address).
      3. Register two Matching Donors with different caps via `POST /campaigns/{id}/matching-tx` → offline sign → RPC broadcast.
      4. Make multiple Normal Donor donations (including a repeat donation from the same donor) via `POST /campaigns/{id}/donate-tx` → offline sign → RPC broadcast.
      5. Wait past `endTime` for the microservice's Chain Monitor to auto-settle Matching Donors and mint Impact NFTs.
      6. Query discovery endpoints (`/matching-donors`, `/donors`, `/nfts`) and verify on-chain `CGT` balances (beneficiary + partial matching refund) and `CampaignImpactNFT` ownership + `impactAmount = matchedSlice` + off-chain `overall_impact`.
      7. Optionally exercise `POST .../nfts/{tokenID}/burn` with the Organization's bearer token and verify the burn both in the API and on-chain.

- [ ] **Task 6B.3 — End-to-End Wrapper Script & Verification**
  - Create `scripts/run-demo.sh` (keeping `mise.toml` strictly owned by [Stream 6A](06a-integration-stack.md) to avoid merge conflicts) to run `cgt-setup` followed by `cascade-sim demo`.
  - Once Stream 6A merges, verify the full end-to-end scenario cleanly passes against `docker compose up -d --wait`.

---

## Exit Criteria

- `go build` / `go test` passes for `backend/cmd/cgt-setup` and `backend/cmd/cascade-sim`.
- `cgt-setup` deploys `CGT` and funds configured Besu dev accounts from `configs/cgt-dev.json`.
- `cascade-sim demo` completes a full multi-donor, multi-matching-donor cascading campaign lifecycle against the live Docker Compose stack with all assertions passing.
