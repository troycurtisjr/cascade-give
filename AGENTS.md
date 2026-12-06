# AGENTS.md

## Overview & Layout

`cascade-give` is an Ethereum-backed donation campaign service:
- `contracts/` — Solidity smart contracts (`pragma solidity =0.8.38;`, Prague EVM target) and `contracts/lib/openzeppelin-contracts` git submodule (`v5.6.1`).
- `backend/` — Go HTTP API service (module `github.com/troycurtisjr/cascade-give`, root is `backend/`, **not** repo root):
  - `cmd/cascade-give/` — Entrypoint, env config, structured logging, graceful shutdown.
  - `internal/contracts/` — `//go:generate solc-static` directives, `//go:embed` of gitignored `artifacts/`, ABI packing, and custom-error revert decoding (no `abigen`).
  - `internal/eth/` — BIP-44 HD `KeyStore`, explicit JSON-RPC `Service` (`RPCCaller`), EIP-155 signing, receipt polling, and contract operations.
  - `internal/server/` — `chi/v5` router and HTTP handlers decoupled from `internal/eth` via interfaces.
- `scripts/` — End-to-end scenario scripts against the running API + Besu RPC.
- `docker-compose.yml` — Single-node Hyperledger Besu QBFT dev chain (`:8545` HTTP / `:8546` WS, Chain ID `1337`, 2s blocks, Prague fork, zero gas, 10 prefunded Hardhat/Anvil mnemonic accounts).

## Commands

Toolchain (Go + `solc-static`) and tasks are pinned in `mise.toml`. Run from repo root:

```bash
git submodule update --init   # Initialize OpenZeppelin Contracts v5.6.1 submodule after cloning
mise run generate             # Compile Solidity contracts into backend/internal/contracts/artifacts/
mise run test                 # Run `generate` + `go test ./...` in backend/ (no Besu node required)
mise run build                # Run `generate` + build backend/bin/cascade-give
mise run server               # Build and run the HTTP API server
docker compose up -d --wait   # Start local Besu chain for manual/e2e testing (`docker compose down` wipes state)
```

When invoking `go` directly (e.g. `go test -C backend ./internal/contracts -run TestName`), run `mise run generate` first after cloning or editing `.sol` files so `//go:embed` artifacts exist.

## Architecture & Guardrails

- **Solidity & Artifacts**: Keep `pragma solidity =0.8.38;` in project contracts and `--evm-version prague` aligned across `contracts/`, `//go:generate`, Besu genesis, and EVM tests (OpenZeppelin `v5.6.1` is mapped via `@openzeppelin/contracts/=lib/openzeppelin-contracts/contracts/`). Pack/unpack calls, events, and custom errors via `go-ethereum/accounts/abi`.
- **RPC & Nonce Locking (`internal/eth`)**:
  - `Service` uses `RPCCaller` (`CallContext`) with explicit JSON-RPC calls rather than `ethclient.Client`, signing `types.LegacyTx` with `types.NewEIP155Signer` and RLP-encoding raw transactions.
  - `KeyStore.Acquire(addr)` locks a **per-account mutex**: hold it from pending nonce lookup through `eth_sendRawTransaction`, and call `unlock()` **before** polling for the receipt.
  - Verify deployed code via `eth_getCode` (`eth.ErrContractNotFound`) before calling/transacting with contract addresses; classify RPC/EVM reverts into `eth.ErrExecutionReverted` (decoding custom Solidity errors when revert data is present).
- **HTTP Conventions (`internal/server`)**:
  - Represent all ETH amounts in JSON requests/responses as **positive base-10 integer strings in wei** (internal types use `*big.Int`).
  - Enforce strict JSON request decoding: 64 KiB body limit (`http.MaxBytesReader`), `DisallowUnknownFields()`, and single JSON object check.
  - Error status mapping: `400` validation/JSON errors, `404` `eth.ErrContractNotFound`, `422` `eth.ErrUnknownAccount` or `eth.ErrExecutionReverted`, `504` context timeout/cancel, `502` upstream RPC errors, `503` nil service dependency.
- **Testing Patterns** (black-box `package <name>_test`, self-contained without external nodes):
  - `internal/contracts`: Execute compiled bytecode directly in an in-memory `go-ethereum` EVM (`core/vm/runtime` + `core/state.StateDB`, Prague fork at timestamp `0`) to test full contract lifecycles and custom error reverts.
  - `internal/eth`: Mock `RPCCaller` RLP-decoding raw signed transactions to verify EIP-155 signatures, nonces, calldata, receipt polling, and revert classification.
  - `internal/server`: `httptest` with mock service interfaces verifying status codes, strict JSON validation, and response schemas.
