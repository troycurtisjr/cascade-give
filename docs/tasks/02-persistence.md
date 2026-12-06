# Stream 2: Postgres Persistence Layer

- **Branch**: `stream/2-persistence`
- **Depends On**: [Phase 0: Foundation](00-foundation.md)
- **Owned Paths**: `backend/internal/db/`
- **References**: [DESIGN.md](../DESIGN.md#persistence-overview-postgres), [PLAN.md](../PLAN.md)

## Goal

Implement the Postgres schema, embedded migration runner, and `pgx/v5` repository satisfying `domain.Store`, supporting exact `uint256` token arithmetic (`NUMERIC(78, 0)`), idempotent chain log persistence, and off-chain donor cascading impact calculations.

---

## Tasks

- [ ] **Task 2.1 — Embedded SQL Schema & Migration Runner**
  - Create `backend/internal/db/migrations/001_init.sql` (embedded via `//go:embed`) and an idempotent `Migrate(ctx, pool)` helper:
    - `organizations`: `id UUID PRIMARY KEY`, `name TEXT NOT NULL`, `mission TEXT NOT NULL`, `wallet_address TEXT NOT NULL UNIQUE`, `private_key_hex TEXT NOT NULL`, `api_token_hash TEXT NOT NULL UNIQUE`, `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
    - `campaigns`: `id UUID PRIMARY KEY`, `org_id UUID NOT NULL REFERENCES organizations(id)`, `name TEXT NOT NULL`, `description TEXT NOT NULL`, `token_address TEXT NOT NULL`, `beneficiary_address TEXT NOT NULL`, `contract_address TEXT NOT NULL UNIQUE`, `nft_contract_address TEXT NOT NULL UNIQUE`, `end_time TIMESTAMPTZ NOT NULL`, `status TEXT NOT NULL`, `seed_block BIGINT NOT NULL`, `last_scanned_block BIGINT NOT NULL`, `created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
    - `donations`: `id UUID PRIMARY KEY`, `campaign_id UUID NOT NULL REFERENCES campaigns(id)`, `donor_address TEXT NOT NULL`, `amount NUMERIC(78, 0) NOT NULL`, `block_number BIGINT NOT NULL`, `tx_hash TEXT NOT NULL`, `log_index INT NOT NULL`, `UNIQUE (tx_hash, log_index)`
    - `matching_donors`: `id UUID PRIMARY KEY`, `campaign_id UUID NOT NULL REFERENCES campaigns(id)`, `donor_address TEXT NOT NULL`, `committed_amount NUMERIC(78, 0) NOT NULL`, `status TEXT NOT NULL`, `matched_amount NUMERIC(78, 0)`, `refunded_amount NUMERIC(78, 0)`, `block_number BIGINT NOT NULL`, `tx_hash TEXT NOT NULL`, `UNIQUE (campaign_id, donor_address)`
    - `impact_nfts`: `id UUID PRIMARY KEY`, `campaign_id UUID NOT NULL REFERENCES campaigns(id)`, `token_id NUMERIC(78, 0) NOT NULL`, `donor_address TEXT NOT NULL`, `matching_donor_address TEXT NOT NULL`, `impact_amount NUMERIC(78, 0) NOT NULL`, `tx_hash TEXT NOT NULL`, `burned BOOLEAN NOT NULL DEFAULT FALSE`, `UNIQUE (campaign_id, token_id)`
    - Add indexes on `campaigns(org_id)`, `campaigns(status)`, `donations(campaign_id, block_number, log_index)`, and `impact_nfts(campaign_id, donor_address)`.
  - Implement `*big.Int` ↔ `NUMERIC(78, 0)` text conversion helpers and canonical checksum/lowercase address normalization.

- [ ] **Task 2.2 — Organization & Campaign Repository Methods**
  - Implement `Store` methods on `*PostgresStore` (`pgxpool.Pool`):
    - `CreateOrganization`, `GetOrganization`, `ListOrganizations` (with optional search query on `name`/`mission`), and `GetOrganizationByTokenHash` (mapping missing rows to `domain.ErrNotFound` / auth lookup).
    - `CreateCampaign`, `GetCampaign`, `ListCampaigns` (filtering by `OrgID`, `Status`, and case-insensitive `Query` across campaign/org name & description).
    - `ListActiveOrScanPendingCampaigns` (for the chain monitor), `UpdateCampaignScanCursor`, and `MarkCampaignEnded`.

- [ ] **Task 2.3 — Idempotent Chain Event & Impact NFT Methods**
  - Implement idempotent event ingestion so re-scanning blocks after a crash/restart never creates duplicates:
    - `RecordDonation` (`ON CONFLICT (tx_hash, log_index) DO NOTHING`)
    - `RecordNewMatchingDonor` (`ON CONFLICT (campaign_id, donor_address) DO NOTHING`)
    - `RecordMatchingSettlement` (updates `status = 'settled'`, `matched_amount`, `refunded_amount` for `(campaign_id, donor_address)`)
  - Implement monitor & API query methods:
    - `ListDonationsByCampaign` ordered strictly by `(block_number ASC, log_index ASC)`
    - `ListMatchingDonorsByCampaign` and `ListUnsettledMatchingDonors`
    - `RecordImpactNFT` (`ON CONFLICT (campaign_id, token_id) DO NOTHING`), `ListImpactNFTsByCampaign`, and `MarkImpactNFTBurned`

- [ ] **Task 2.4 — Donor Cascading Impact Rollup Query**
  - Implement `ListDonorImpactSummaries(ctx, campaignID)`:
    - Aggregates total donated per `donor_address` from `donations` (ordered by first donation block/log index).
    - Joins aggregated non-burned `impact_amount` per `donor_address` from `impact_nfts`.
    - Computes `overall_impact = total_donated + COALESCE(total_matched_unlocked, 0)` directly using exact `NUMERIC(78, 0)` arithmetic and returns `[]domain.DonorImpactSummary`.

- [ ] **Task 2.5 — Persistence Test Suite (`db_test`)**
  - Write unit tests for `*big.Int` numeric serialization/parsing and integration tests gated on `TEST_DATABASE_URL` (using isolated per-test schemas or truncated tables so tests run cleanly against any Postgres instance):
    - Verify org creation & token hash lookup.
    - Verify campaign filtering, scan cursor progression, and `uint256` max-precision values (`> 10^18` base units).
    - Verify idempotent duplicate log insertion (`RecordDonation`, `RecordNewMatchingDonor`, `RecordMatchingSettlement`).
    - Verify `ListDonorImpactSummaries` accurately computes `total_donated`, `total_matched_unlocked` (excluding burned NFTs), and `overall_impact` across multi-donation and multi-matching-donor scenarios.

---

## Exit Criteria

- `go test -C backend ./internal/db/...` passes (unit tests always run; full SQL suite passes when `TEST_DATABASE_URL` points to a local Postgres container).
