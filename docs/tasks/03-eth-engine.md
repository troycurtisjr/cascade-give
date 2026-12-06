# Stream 3: Ethereum JSON-RPC, Signing & Unsigned-Tx Engine

- **Branch**: `stream/3-eth-engine`
- **Depends On**: [Phase 0: Foundation](00-foundation.md)
- **Owned Paths**: `backend/internal/eth/`
- **References**: [DESIGN.md](../DESIGN.md#microservice), [PLAN.md](../PLAN.md)

## Goal

Implement explicit raw JSON-RPC chain interactions (`RPCCaller`), Organization keypair generation, per-account nonce-locked offline EIP-155 signing (`gasPrice = 0` for zero-gas Besu) with receipt polling, ERC-20 `allowance` inspection, and the unsigned transaction sequence builder (`[approve, call]` vs `[call]`).

---

## Tasks

- [ ] **Task 3.1 — Raw JSON-RPC Client & Read Primitives**
  - Define `RPCCaller` (`CallContext(ctx, result, method, args...) error`) compatible with `go-ethereum/rpc.Client`.
  - Implement explicit JSON-RPC wrappers without `ethclient.Client`:
    - `ChainID(ctx)` (`eth_chainId`)
    - `LatestBlockHeader(ctx)` (`eth_getBlockByNumber("latest", false)` returning block `Number` and Unix `Timestamp`)
    - `CodeAt(ctx, addr)` + `EnsureContractDeployed(ctx, addr)` (`eth_getCode`, returning `domain.ErrContractNotFound` when code is empty)
    - `PendingNonceAt(ctx, addr)` (`eth_getTransactionCount(addr, "pending")`)
    - `EstimateGas(ctx, callMsg)` (`eth_estimateGas`, classifying revert errors via an injected revert-decoder callback into `domain.ErrExecutionReverted`)
    - `CallContract(ctx, to, data)` (`eth_call` at `"latest"`, extracting revert data on RPC errors)
    - `FilterLogs(ctx, addresses, fromBlock, toBlock, topics)` (`eth_getLogs`)

- [ ] **Task 3.2 — Key Generation & Nonce-Locked Offline Signer**
  - Implement `GenerateAccount()` using `crypto.GenerateKey()`, returning `(common.Address, privateKeyHex string, error)`.
  - Implement per-address mutex locking (`NonceLocker` keyed by `common.Address`) so concurrent transactions from the same Organization key (e.g., settling multiple matching donors or minting multiple Impact NFTs) never collide on nonces:
    - Acquire the per-address lock → fetch `PendingNonceAt` → estimate gas (with sensible fallback/headroom) → construct `types.LegacyTx` with `GasPrice = 0` → sign offline with `types.NewEIP155Signer(chainID)` → RLP-encode and broadcast via `eth_sendRawTransaction` → **release the per-address lock** before polling for the receipt.
  - Implement `WaitMined(ctx, txHash)` polling `eth_getTransactionReceipt`:
    - Returns receipt (including `ContractAddress` on deploys, `BlockNumber`, `Logs`).
    - If `receipt.Status == 0`, replays the call via `eth_call` at `receipt.BlockNumber` (or inspects revert reason) and decodes revert data into `domain.ErrExecutionReverted`.

- [ ] **Task 3.3 — ERC-20 Allowance & Unsigned Transaction Sequence Builder**
  - Implement minimal standard ERC-20 ABI helpers inside `internal/eth` for `allowance(address,address)` and `approve(address,uint256)` so `internal/eth` has zero compile-time dependency on Stream 1 (`internal/contracts`).
  - Implement `BuildTokenCallTxs(ctx, params)` (given `From`, `TokenAddress`, `SpenderAndTarget`, `Amount`, `CallData`, `CallDescription`):
    - Verifies `TokenAddress` and `SpenderAndTarget` have deployed bytecode (`EnsureContractDeployed`).
    - Queries `ERC20.allowance(From, SpenderAndTarget)`, `PendingNonceAt(From)`, and `ChainID`.
    - If `allowance < Amount`:
      - Builds Tx 1 (`To = TokenAddress`, `Nonce = N`, `Data = approve(SpenderAndTarget, Amount)`, `GasPrice = 0`, `Value = 0`, estimated/safe `GasLimit`).
      - Builds Tx 2 (`To = SpenderAndTarget`, `Nonce = N + 1`, `Data = CallData`, `GasPrice = 0`, `Value = 0`, safe `GasLimit` since `eth_estimateGas` before `approve` is mined would revert on `allowance`).
      - Returns `[Tx1, Tx2]`.
    - If `allowance >= Amount`:
      - Estimates gas for `CallData` (surfacing any revert immediately as `domain.ErrExecutionReverted`) and returns `[Tx1]` with `Nonce = N`.

- [ ] **Task 3.4 — Mock-RPC Unit Test Suite (`eth_test`)**
  - Write black-box tests in `backend/internal/eth/eth_test.go` using a mock `RPCCaller`:
    - RLP-decode raw hex payloads sent to `eth_sendRawTransaction` and recover the sender via `types.Sender(types.NewEIP155Signer(chainID), tx)` to verify EIP-155 signatures, `GasPrice == 0`, destination, and calldata.
    - Test concurrent sends from the same Organization private key and verify strictly sequential nonces and lock release prior to receipt polling.
    - Test `EnsureContractDeployed` returning `domain.ErrContractNotFound` on `"0x"`.
    - Test reverted receipt (`status: "0x0"`) and `eth_estimateGas` revert data classification into `domain.ErrExecutionReverted`.
    - Test `BuildTokenCallTxs` returning 2 sequential-nonce transactions when allowance is insufficient vs 1 transaction when allowance is sufficient.

---

## Exit Criteria

- `go test -C backend ./internal/eth/...` passes completely offline using mock `RPCCaller` tests.
