# Stream 5: HTTP API & Auth Layer

- **Branch**: `stream/5-http-api`
- **Depends On**: [Phase 0: Foundation](00-foundation.md)
- **Owned Paths**: `backend/internal/server/`
- **References**: [DESIGN.md](../DESIGN.md#api), [PLAN.md](../PLAN.md)

## Goal

Implement the `chi/v5` HTTP router, Organization bearer-token authentication middleware, strict JSON request validation, error-to-status mapping, and all Organization, Discovery, and Unsigned Transaction endpoints decoupled via `domain.Service`.

---

## Tasks

- [x] **Task 5.1 — Router Scaffolding, Strict JSON Codec & Auth Middleware**
  - Set up `chi/v5` router (`NewHandler(svc domain.Service) http.Handler`) with `GET /healthz`.
  - Enforce strict JSON request decoding:
    - `64 KiB` body limit via `http.MaxBytesReader`
    - `json.Decoder` with `DisallowUnknownFields()` and single-JSON-object check
    - Positive base-10 integer string parsing for all ERC-20 token amounts (`*big.Int`) and `0x`-prefixed 20-byte hex address validation
  - Map `domain` sentinel errors consistently to HTTP status codes:
    - `400` `ErrValidation` / malformed JSON
    - `401` `ErrUnauthorized` (missing/invalid `Authorization: Bearer <token>`)
    - `403` `ErrForbidden` (valid org token, but for a different `{orgID}`)
    - `404` `ErrNotFound` / `ErrContractNotFound`
    - `409` `ErrConflict`
    - `422` `ErrCampaignEnded` / `ErrExecutionReverted`
    - `504` context deadline/cancellation, `502` upstream RPC/DB failures, `503` nil service
  - Implement Organization auth middleware extracting `Authorization: Bearer <token>`, resolving the Organization via `svc`, and verifying `{orgID}` path ownership.

- [x] **Task 5.2 — Organization Endpoints**
  - `POST /organizations` *(public signup)*:
    - Request: `{ "name": "...", "mission": "..." }`
    - Response (`201`): `{ "id", "name", "mission", "wallet_address", "api_token", "created_at" }` (returning the plaintext `api_token` once on creation).
  - `GET /organizations/{orgID}/campaigns` *(public or org read)*:
    - Lists all campaigns belonging to `{orgID}` and their current status (`in_progress` / `ended`).
  - `POST /organizations/{orgID}/campaigns` *(requires `{orgID}` bearer token)*:
    - Request requires explicit fields: `{ "name", "description", "end_time" (RFC3339 or Unix seconds), "beneficiary", "token" }`.
    - Response (`201`): full campaign object including deployed `contract_address`, `nft_contract_address`, `seed_block`, and `status`.
  - `POST /organizations/{orgID}/campaigns/{campaignID}/nfts/{tokenID}/burn` *(requires `{orgID}` bearer token)*:
    - Burns the specified Impact NFT on-chain and updates its DB record, returning the updated NFT record (`200`).

- [x] **Task 5.3 — Public Discovery Endpoints**
  - `GET /organizations` (supports `?q=` search filter on name/mission) and `GET /organizations/{orgID}` (omitting secrets).
  - `GET /campaigns` (supports `?q=`, `?status=`, `?org_id=` filters) and `GET /campaigns/{campaignID}`.
  - `GET /campaigns/{campaignID}/matching-donors`:
    - Returns Matching Donors with `status` (`in_progress` | `settled`) and base-10 string amounts (`committed_amount`, `matched_amount`, `refunded_amount`).
  - `GET /campaigns/{campaignID}/donors`:
    - Returns both individual `donations` and per-donor summaries (`donor_address`, `total_donated`, `total_matched_unlocked`, `overall_impact`).
  - `GET /campaigns/{campaignID}/nfts`:
    - Returns minted Impact NFTs recorded for the campaign (`token_id`, `donor_address`, `matching_donor_address`, `impact_amount`, `tx_hash`, `burned`).

- [x] **Task 5.4 — Donor & Matching Donor Unsigned Transaction Endpoints**
  - `POST /campaigns/{campaignID}/matching-tx`:
    - Request: `{ "from": "0x...", "amount": "1000..." }`
    - Response (`200`): `{ "transactions": [ { "from", "to", "nonce", "gas_limit", "gas_price", "value", "data", "chain_id", "description" }, ... ] }`
  - `POST /campaigns/{campaignID}/donate-tx`:
    - Request: `{ "from": "0x...", "amount": "600..." }`
    - Response (`200`): `{ "transactions": [ ... ] }`

- [x] **Task 5.5 — `httptest` Test Suite (`server_test`)**
  - Write black-box tests in `backend/internal/server/server_test.go` with a mock `domain.Service`:
    - Test Org signup, bearer-token authentication (`401` missing/bad token, `403` wrong org ID), campaign creation validation (requiring all 5 fields), and NFT burn route.
    - Test discovery filters and base-10 string serialization of large `uint256` values (including `overall_impact`).
    - Test unsigned transaction endpoints, unknown JSON field rejection, oversized body rejection, and all sentinel error status mappings.

---

## Exit Criteria

- `go test -C backend ./internal/server/...` passes with full route, auth, validation, and status-code coverage.
