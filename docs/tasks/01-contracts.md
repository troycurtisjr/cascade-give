# Stream 1: Smart Contracts & ABI Codec

- **Branch**: `stream/1-contracts`
- **Depends On**: [Phase 0: Foundation](00-foundation.md)
- **Owned Paths**: `contracts/`, `backend/internal/contracts/`
- **References**: [DESIGN.md](../DESIGN.md#contracts), [PLAN.md](../PLAN.md)

## Goal

Implement the Solidity smart contracts (`CascadeGiveToken`, `CampaignImpactNFT`, `Campaign`) targeting Solidity `=0.8.38` (`--evm-version prague`), embed compiled artifacts into Go, expose ABI packing/event-decoding/revert-decoding helpers implementing `domain.ContractCodec`, and validate all contract behaviors in an in-memory `go-ethereum` EVM without needing an external node.

---

## Tasks

- [xx] **Task 1.1 — Implement `CascadeGiveToken.sol` (`CGT`)**
  - Create `contracts/CascadeGiveToken.sol` (`pragma solidity =0.8.38;`) inheriting OpenZeppelin `ERC20("Cascade Give Token", "CGT")` and `Ownable`.
  - Expose `mint(address to, uint256 amount) external onlyOwner` for local dev setup and testing.

- [x] **Task 1.2 — Implement `CampaignImpactNFT.sol`**
  - Create `contracts/CampaignImpactNFT.sol` (`pragma solidity =0.8.38;`) inheriting OpenZeppelin `ERC721` and `Ownable`:
    - Constructor takes `(address initialOwner, address campaignAddress)`.
    - Stores `ImpactData { address donor; address matchingDonor; uint256 impactAmount; }` per `tokenId` (auto-incrementing from `1`).
    - Tracks active `(donor, matchingDonor)` pairs in storage to prevent duplicate minting.
    - `mint(address donor, address matchingDonor, uint256 impactAmount) external onlyOwner returns (uint256 tokenId)`:
      - Reverts with custom errors if the associated `Campaign` has not ended (`!ICampaign(campaign).ended()`), `donor == address(0)`, `matchingDonor == address(0)`, `impactAmount == 0`, or `(donor, matchingDonor)` already has an active NFT.
      - Mints to `donor`, stores `ImpactData`, marks `(donor, matchingDonor)` active, and emits `ImpactMinted(tokenId, donor, matchingDonor, impactAmount)`.
    - `burn(uint256 tokenId) external onlyOwner`:
      - Clears the `(donor, matchingDonor)` entry from the active set, deletes `ImpactData`, burns the token (`_burn(tokenId)`), and emits `ImpactBurned(tokenId, donor, matchingDonor)`.
    - Standard ERC-721 transfers remain unrestricted for token owners.

- [ ] **Task 1.3 — Implement `Campaign.sol`**
  - Create `contracts/Campaign.sol` (`pragma solidity =0.8.38;`) using OpenZeppelin `IERC20` / `SafeERC20`:
    - Constructor takes `(address token, uint64 endTime, address beneficiary)`:
      - Validates non-zero addresses (`ZeroAddress`) and valid `endTime`, sets immutable configuration, and deploys `impactNFT = new CampaignImpactNFT(msg.sender, address(this))`.
    - State getters: `token()`, `endTime()`, `beneficiary()`, `impactNFT()`, `ended()`, `totalDonated()`, `matchingCommitments(address)`.
    - `registerMatchingDonor(uint256 amount) external`:
      - Reverts if `ended || block.timestamp >= endTime` (`CampaignAlreadyEnded`), `amount == 0` (`ZeroAmount`), or `matchingCommitments[msg.sender] != 0` (`MatchingDonorAlreadyRegistered`).
      - Pulls `amount` tokens from `msg.sender` into `address(this)` via `safeTransferFrom`, records `matchingCommitments[msg.sender] = amount`, and emits `NewMatchingDonor(msg.sender, amount)`.
    - `donate(uint256 amount) external`:
      - Reverts if `ended || block.timestamp >= endTime` (`CampaignAlreadyEnded`) or `amount == 0` (`ZeroAmount`).
      - Pulls `amount` tokens from `msg.sender` directly to `beneficiary` via `safeTransferFrom`, increments `totalDonated += amount`, and emits `Donation(msg.sender, amount)`.
    - `endCampaign() public`:
      - Reverts if `block.timestamp < endTime` (`CampaignNotYetEnded`).
      - If `!ended`, sets `ended = true` and emits `CampaignEnded()` (idempotent no-op if already `ended`).
    - `settleMatchingDonation(address matchingDonor) external`:
      - Permissionless post-`endTime`: calls `endCampaign()`.
      - Reads `commitment = matchingCommitments[matchingDonor]`; reverts if `commitment == 0` (`NoMatchingCommitment`).
      - Sets `matchingCommitments[matchingDonor] = 0` before external calls.
      - Computes `matched = min(commitment, totalDonated)` and `refunded = commitment - matched`.
      - Transfers `matched` (if `> 0`) to `beneficiary` and `refunded` (if `> 0`) back to `matchingDonor`.
      - Emits `MatchingDonationSettled(matchingDonor, matched, refunded)`.

- [ ] **Task 1.4 — Go Artifact Generation & `ContractCodec` Implementation (`backend/internal/contracts/`)**
  - Add `//go:generate solc-static --evm-version prague --abi --bin --overwrite @openzeppelin/contracts/=...` directives compiling all three contracts into gitignored `backend/internal/contracts/artifacts/`.
  - Embed `.abi` and `.bin` files via `//go:embed` and implement `domain.ContractCodec` (plus `CGT` deploy/mint/approve/allowance packers for dev tooling and unsigned-tx helpers):
    - Deploy bytecode + constructor arg packers (`PackDeployCampaign`, `PackDeployCGT`).
    - Calldata packers for `Campaign`, `CampaignImpactNFT`, and `CGT` / `IERC20`.
    - Event topic filters and log decoders (`ParseCampaignLog`, `ParseImpactMinted`).
    - Custom error revert decoder (`DecodeRevert(data []byte) error` wrapping `domain.ErrExecutionReverted` with error name + arguments, plus standard `Error(string)` / `Panic(uint256)`).

- [ ] **Task 1.5 — In-Memory EVM Lifecycle & Revert Tests (`contracts_test`)**
  - Using `go-ethereum` in-memory EVM (`core/vm` + `core/state.StateDB`, Prague rules), write black-box tests in `backend/internal/contracts/contracts_test.go`:
    - Deploy `CGT`, mint balances to test donors and matching donors, deploy `Campaign` via an Org caller, and verify `CampaignImpactNFT` ownership belongs to the Org.
    - Test `approve` + `registerMatchingDonor` + `donate` flows and balance movements.
    - Advance EVM block timestamp past `endTime`, settle multiple matching donors (covering full match, partial match + refund, and zero donations full refund) triggered by third-party callers.
    - Test `CampaignImpactNFT` minting post-end, duplicate `(donor, matchingDonor)` rejection, pre-end mint rejection, `burn` clearing duplicate lock + successful re-mint, and standard ERC-721 owner transfer.
    - Verify `DecodeRevert` decodes custom Solidity errors accurately.

---

## Exit Criteria

- `mise run generate` compiles all contracts cleanly with Solidity `0.8.38` (`prague`).
- `go test -C backend ./internal/contracts/...` passes with 100% self-contained in-memory EVM tests.
