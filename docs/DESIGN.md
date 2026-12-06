# Cascade Give

dApp microservice for matching funds campaigns, named "Cascade Give". This is a test/exploration project, and while it is meant to try to exercise all the important parts and workflows of such an effort, it is not intended nor expected to be a fully production ready project. The focus should be on fully implementing the required actions in a complete thread, without going too heavy on every conceivable production edge case. Rapid implementation, demonstration, and understandability is more important than a comprehensive solution.

## Actors

- **Fundraising Organization**
  - Creates accounts on the platform, starts and manages Campaigns, and owns the resulting Campaign Impact NFT contracts.
- **Donor**
  - Searches for organizations and campaigns, donates ERC-20 tokens to active campaigns, and receives Impact NFTs once matching commitments settle.
- **Matching Donor**
  - Searches for organizations and campaigns, and escrows ERC-20 matching donation commitments into active campaigns.

## Matching & Cascade Mechanics

- **Independent Parallel Matching**: Multiple Matching Donors can commit funds to the same campaign. Each Matching Donor's commitment is evaluated independently 1:1 against the campaign's chronological donation stream up to that Matching Donor's cap (`min(commitment, totalDonated)`). A single donation can therefore "cascade" across multiple Matching Donors.
- **Chronological Attribution & Aggregation**: When a Matching Donor's commitment settles, donations are walked in chain order (`blockNumber`, `logIndex`) until the matched amount is exhausted. If the same Donor donated multiple times to the campaign, all of their matched slices for that Matching Donor are summed together.
- **Impact NFT Value vs. Overall Impact**:
  - Each `(donor, matchingDonor)` pair with a non-zero matched amount receives a single Impact NFT recording `impactAmount = matchedSlice` — strictly the matching funds unlocked from that specific Matching Donor, so summing a donor's Impact NFTs across multiple Matching Donors never double-counts the donor's own contribution.
  - A donor's **overall cascading impact** in a campaign (`totalDonatedByDonor + sum(impactNFTs)`) can be computed off-chain by the microservice and surfaced through the API.
  - *Example*: Donor 1 donates 60 CGT, then Donor 2 donates 60 CGT (120 CGT total). Matching Donor A committed 100 CGT and Matching Donor B committed 50 CGT.
    - Against A (100 CGT matched): Donor 1 unlocks 60 → NFT `(D1, A, impact=60)`; Donor 2 unlocks 40 → NFT `(D2, A, impact=40)`.
    - Against B (50 CGT matched): Donor 1 unlocks 50 → NFT `(D1, B, impact=50)`; Donor 2 unlocks 0 → no NFT for `(D2, B)`.
    - Overall cascading impact: Donor 1 = `60 + (60 + 50) = 170 CGT`; Donor 2 = `60 + 40 = 100 CGT`.

## Microservice

Written in Go leveraging the `chi` library for routing, `go-ethereum` for chain interaction, and Postgres as a database backend. Besu, Postgres, and the microservice are all orchestrated via Docker Compose.

The service uses offline transaction signing and explicit raw JSON-RPC calls (rather than high-level client wrappers) to demonstrate the underlying mechanics of chain interaction. On the local zero-gas Besu network (`zeroBaseFee: true`, `gasPrice = 0`), freshly generated Organization keys can deploy contracts and submit transactions immediately with zero ETH balance.

### API

- **Organizations**
  - **Signup / Create Account**
    - Inputs: `name`, `mission`.
    - Generates an Ethereum keypair for chain operations and a simple API bearer token for authenticating Organization write operations.
    - Stores the organization record, private key, and API token in Postgres (secure keystore / KMS is out of scope), returning the API token on signup.
  - **Manage Campaigns** *(write endpoints require Organization API token)*
    - List the organization's campaigns and their current status (`in_progress`, `ended`).
    - Create a new campaign:
      - Requires explicit `name`, `description`, `endTime`, `beneficiary` address, and ERC-20 `token` contract address.
      - Deploys the `Campaign` contract on-chain signed by the organization's key (which also deploys the associated `CampaignImpactNFT` owned by the organization).
      - Records campaign metadata, contract addresses, and creation block number in Postgres.
    - Burn an Impact NFT:
      - Allows the owning organization to burn a minted Impact NFT by `tokenId` (calling `burn` on-chain with the org key and updating the DB record) to resolve minting errors.
- **Donors & Public Discovery** *(unauthenticated; chain is authoritative for donor identity)*
  - **Search & Inspect Organizations and Campaigns**
    - Search/list organizations and campaigns (including campaign metadata, addresses, `endTime`, and status).
    - Get a campaign's Matching Donors and their status (`in_progress` vs `settled`, plus committed/matched/refunded amounts).
    - Get a campaign's Donors / Donations list (including computed overall cascading impact per donor: `donated + matched unlocked`).
    - Get a campaign's minted Impact NFTs (as recorded at mint/burn time by the service).
  - **Matching Donors — Unsigned Transaction Builder**
    - Given an in-progress campaign, caller wallet address, and commitment `amount`:
    - Queries chain RPC for current ERC-20 `allowance(caller, campaign)` and pending nonce.
    - Returns the ordered unsigned transaction(s) needed: `[ERC20.approve, Campaign.registerMatchingDonor]` (with sequential nonces) if allowance is insufficient, or `[Campaign.registerMatchingDonor]` otherwise.
    - Caller signs offline and submits directly to the chain's JSON-RPC.
  - **Normal Donors — Unsigned Transaction Builder**
    - Given an in-progress campaign, caller wallet address, and donation `amount`:
    - Queries chain RPC for current ERC-20 `allowance(caller, campaign)` and pending nonce.
    - Returns `[ERC20.approve, Campaign.donate]` or `[Campaign.donate]` as unsigned transaction(s) for offline signing and direct RPC submission.

### Chain Monitoring & Auto-Settlement

- Polls the chain on a regular cadence for the latest block header (number and timestamp).
- **Per-Campaign Log Scanning**:
  - Tracks `last_scanned_block` per campaign, seeded from the campaign's deployment block.
  - Fetches logs in block batches for `Campaign` contract events (subsequent peer-to-peer ERC-721 transfers on `CampaignImpactNFT` are left on-chain only and not indexed):
    - `Donation`: recorded in a dedicated donations table with block/log ordering.
    - `NewMatchingDonor`: recorded in a dedicated matching donors table with `in_progress` status.
    - `CampaignEnded`: updates the campaign's status in Postgres to `ended`.
    - `MatchingDonationSettled`: updates the matching donor record (`settled`, matched/refunded amounts) and triggers Impact NFT minting — walking recorded donations in chronological order against the matched amount, summing per donor, minting one `CampaignImpactNFT` per `(donor, matchingDonor)` using the owning Organization's key, and recording minted NFTs in Postgres.
- **Automated Campaign End & Settlement**:
  - When the latest chain block timestamp reaches or passes an active campaign's `endTime` (and logs up to the current head are caught up):
    - For each unsettled Matching Donor on the campaign, the monitor uses the Organization's key to submit `SettleMatchingDonation(matchingDonor)` (which also ends the campaign on-chain if not yet ended).
    - If a campaign has no Matching Donors when `endTime` passes, the monitor submits `EndCampaign()` using the Organization's key so the campaign cleanly transitions to `ended`.

### Persistence Overview (Postgres)

- `organizations` — Organization profile (`name`, `mission`), Ethereum address & private key, API token.
- `campaigns` — Off-chain metadata (`name`, `description`), on-chain parameters (`token`, `beneficiary`, `endTime`), `campaign` & `impact_nft` contract addresses, status, and block scan cursor.
- `donations` — Indexed `Donation` events with `(block_number, log_index)` ordering for deterministic cascade attribution.
- `matching_donors` — Indexed `NewMatchingDonor` commitments and settlement outcomes (`in_progress` / `settled`, matched & refunded amounts).
- `impact_nfts` — Minted Impact NFT records (`token_id`, `donor`, `matching_donor`, `impact_amount`, burn state).

## Contracts

### Campaign Contract

- Initialized with:
  - `token`: address of the ERC-20 token contract used for donations and matching commitments.
  - `endTime`: Unix timestamp after which donations close and settlement is enabled.
  - `beneficiary`: recipient address for donated and matched tokens.
- Deploys a `CampaignImpactNFT` contract in its constructor, tied to this campaign, with the `Campaign` deployer (`msg.sender`, i.e., the Fundraising Organization) set as its owner.
- Functions:
  - `registerMatchingDonor(uint256 amount)`
    - Requires the campaign has not ended (`block.timestamp < endTime` and not marked ended) and `amount > 0`.
    - Requires the caller does not already have an active commitment on this campaign (one commitment per matching donor address) and has approved the campaign contract to spend at least `amount` tokens.
    - Transfers `amount` tokens from `msg.sender` into escrow in the `Campaign` contract.
    - Records `matchingCommitments[msg.sender] = amount`.
    - Emits `NewMatchingDonor(donor, amount)`.
  - `donate(uint256 amount)`
    - Requires the campaign has not ended (`block.timestamp < endTime` and not marked ended) and `amount > 0`.
    - Requires the caller has approved the campaign contract to spend at least `amount` tokens.
    - Transfers `amount` tokens from `msg.sender` directly to `beneficiary`.
    - Increments `totalDonated` by `amount`.
    - Emits `Donation(donor, amount)`.
  - `settleMatchingDonation(address matchingDonor)`
    - Permissionless once `endTime` has elapsed — callable by the microservice (via the Org key), the Matching Donor, or anyone else.
    - Calls `endCampaign()`.
    - Reads `commitment = matchingCommitments[matchingDonor]` (reverts if zero / already settled) and zeroes it in storage.
    - Computes `matched = min(commitment, totalDonated)` and `refunded = commitment - matched`.
    - Transfers `matched` tokens (if `> 0`) from the `Campaign` contract to `beneficiary`.
    - Transfers `refunded` tokens (if `> 0`) from the `Campaign` contract back to `matchingDonor`.
    - Emits `MatchingDonationSettled(matchingDonor, matched, refunded)`.
  - `endCampaign()`
    - If `block.timestamp < endTime`, reverts.
    - If the campaign is already marked as ended, does nothing (idempotent).
    - Otherwise marks the campaign as ended and emits `CampaignEnded()`.

### Campaign Impact NFT

- Deployed by the `Campaign` contract and compliant with `ERC721` (and `Ownable` owned by the Fundraising Organization).
- **Minting**:
  - Only the owning Fundraising Organization can mint (`mint(donor, matchingDonor, impactAmount)`), and only once the associated `Campaign` has ended.
  - Stores `(donor, matchingDonor, impactAmount)` on-chain per `tokenId` (where `impactAmount = matchedSlice` unlocked from that Matching Donor).
  - Tracks active `(donor, matchingDonor)` pairs on-chain to prevent duplicate minting.
- **Burning**:
  - Owning organization can `burn(tokenId)` to resolve errors in minting, which destroys the token and clears the `(donor, matchingDonor)` pair from the duplicate-prevention set so a corrected NFT can be minted if needed.
- **Transfers**:
  - Standard ERC-721 transfers are enabled so NFT owners can move tokens across wallets (not tracked off-chain by the microservice).

## Dev Setup & Simulation

- **Cascade Give Token (`CGT`)**:
  - Local development ERC-20 token named `"Cascade Give Token"` (`"CGT"`) with minting support for funding test accounts.
  - Deployed and funded via a **separate setup executable** that reads a configuration file specifying chain connection details and which accounts/amounts to fund (drawing from the pregenerated Hardhat/Anvil accounts in the local Besu genesis).
- **Simulation / Demo CLI**:
  - A companion dev helper CLI / script to drive end-to-end scenarios against the running stack — creating organizations and campaigns via the API, requesting unsigned transactions for Normal Donors and Matching Donors, signing them offline with Besu dev account keys, and broadcasting them directly to the Besu JSON-RPC endpoint.
