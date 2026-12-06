# Stream 4: Chain Monitor & Cascade Attribution Engine

- **Branch**: `stream/4-monitor`
- **Depends On**: [Phase 0: Foundation](00-foundation.md)
- **Owned Paths**: `backend/internal/monitor/`
- **References**: [DESIGN.md](../DESIGN.md#chain-monitoring--auto-settlement), [PLAN.md](../PLAN.md)

## Goal

Implement the background chain polling loop, batched per-campaign event scanner, pure chronological cascade attribution calculator (`impactAmount = matchedSlice`), automated post-`endTime` campaign settlement (`settleMatchingDonation` / `endCampaign`), and Impact NFT minting orchestrator against `domain` interfaces.

---

## Tasks

- [ ] **Task 4.1 — Pure Chronological Cascade Attribution Calculator**
  - Implement a pure, deterministic function `ComputeCascadeAttributions(donations []domain.Donation, matchedAmount *big.Int) []CascadeAttribution`:
    - Walks `donations` in chronological order (`block_number ASC, log_index ASC`) while `remainingMatch > 0`.
    - Computes `slice = min(donation.Amount, remainingMatch)` and decrements `remainingMatch -= slice`.
    - Aggregates `slice` sums per unique `DonorAddress` (preserving first-seen donor order for deterministic mint ordering).
    - Emits `CascadeAttribution{Donor: addr, ImpactAmount: totalMatchedSlice}` for each donor with `totalMatchedSlice > 0` (strictly `matchedSlice` — **excluding** the donor's own contribution so summing NFTs across multiple Matching Donors never double-counts the base donation).

- [ ] **Task 4.2 — Batched Per-Campaign Event Log Scanner**
  - Define a narrow chain interface required by the monitor (latest block header, `FilterLogs`, `SettleMatchingDonation`, `EndCampaign`, `MintImpactNFT`).
  - Implement batched scanning from `campaign.LastScannedBlock` (seeded from `SeedBlock` at deployment, scanning `[nextBlock .. min(nextBlock + batchSize - 1, head.Number)]`):
    - Decodes `Campaign` events via `domain.ContractCodec`:
      - `Donation` → `Store.RecordDonation`
      - `NewMatchingDonor` → `Store.RecordNewMatchingDonor`
      - `CampaignEnded` → `Store.MarkCampaignEnded`
      - `MatchingDonationSettled` → `Store.RecordMatchingSettlement` + queues/runs Impact NFT minting for that `(campaign, matchingDonor)`
    - Advances `Store.UpdateCampaignScanCursor` only after all events in the batch are persisted.

- [ ] **Task 4.3 — Automated Post-`endTime` Campaign End & Settlement**
  - Once a campaign's `LastScannedBlock` is caught up to `head.Number` and `head.Timestamp >= campaign.EndTime`:
    - Fetch unsettled Matching Donors for the campaign from `Store`.
    - If one or more unsettled Matching Donors exist: submit `settleMatchingDonation(matchingDonor)` on-chain using the owning Organization's private key (retrieved via `Store.GetOrganization(campaign.OrgID)`). Note that the resulting `CampaignEnded` and `MatchingDonationSettled` logs are ingested cleanly on the next scan pass (or immediately).
    - If **zero** Matching Donors exist and `campaign.Status == "in_progress"`: submit `endCampaign()` using the owning Organization's key so `CampaignEnded` is emitted on-chain and the campaign transitions to `ended`.

- [ ] **Task 4.4 — Resilient Impact NFT Minting Orchestrator**
  - When a Matching Donor commitment is `settled` with `matchedAmount > 0`:
    - Load ordered campaign donations and existing non-burned `ImpactNFT`s for `(campaignID, matchingDonor)` from `Store`.
    - Compute `ComputeCascadeAttributions(donations, matchedAmount)`.
    - For each attributed donor not yet recorded (and not already minted on-chain if recovering from a mid-batch restart):
      - Call `MintImpactNFT` on `campaign.NFTContractAddress` signed by the owning Organization's key, extracting `tokenId` and `txHash` from the receipt.
      - Persist `domain.ImpactNFT` via `Store.RecordImpactNFT`.

- [ ] **Task 4.5 — Monitor Polling Loop & Unit Test Suite (`monitor_test`)**
  - Implement `Monitor.Run(ctx)` ticking on a configurable `pollInterval` with clean context cancellation.
  - Write comprehensive black-box tests in `backend/internal/monitor/monitor_test.go` using in-memory `domain` mocks:
    - Verify the exact [DESIGN.md](../DESIGN.md#matching--cascade-mechanics) example (Donor 1: 60, Donor 2: 60; Matching Donor A: 100 → NFTs `(D1, A, 60)` & `(D2, A, 40)`; Matching Donor B: 50 → NFT `(D1, B, 50)`).
    - Verify repeat donations by the same donor aggregate into a single NFT per `(donor, matchingDonor)`.
    - Verify multi-batch log scanning cursor progression.
    - Verify automatic post-`endTime` settlement with matching donors and `endCampaign()` fallback when there are zero matching donors.
    - Verify idempotency when retrying after simulated RPC errors during NFT minting.

---

## Exit Criteria

- `go test -C backend ./internal/monitor/...` passes completely offline with fast deterministic mock tests.
