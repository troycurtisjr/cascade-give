package eth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// GenerateAccount creates a new secp256k1 keypair via crypto.GenerateKey and returns
// its Ethereum address and hex-encoded private key (64 hex chars, no 0x prefix).
func GenerateAccount() (common.Address, string, error) {
	key, err := crypto.GenerateKey()
	if err != nil {
		return common.Address{}, "", fmt.Errorf("generate ecdsa key: %w", err)
	}
	return crypto.PubkeyToAddress(key.PublicKey), hex.EncodeToString(crypto.FromECDSA(key)), nil
}

// ParsePrivateKey decodes a hex-encoded secp256k1 private key (optional 0x prefix)
// and returns the key along with its derived Ethereum address.
func ParsePrivateKey(privateKeyHex string) (*ecdsa.PrivateKey, common.Address, error) {
	trimmed := strings.TrimSpace(privateKeyHex)
	trimmed = strings.TrimPrefix(strings.TrimPrefix(trimmed, "0x"), "0X")
	key, err := crypto.HexToECDSA(trimmed)
	if err != nil {
		return nil, common.Address{}, fmt.Errorf("%w: invalid private key: %v", domain.ErrValidation, err)
	}
	return key, crypto.PubkeyToAddress(key.PublicKey), nil
}

// NonceLocker provides one mutex per sender address so that the pending-nonce
// lookup through raw transaction broadcast is serialized per account.
type NonceLocker struct {
	mu    sync.Mutex
	locks map[common.Address]*sync.Mutex
}

// NewNonceLocker returns an empty NonceLocker.
func NewNonceLocker() *NonceLocker {
	return &NonceLocker{locks: make(map[common.Address]*sync.Mutex)}
}

// Lock acquires the mutex for addr and returns an idempotent unlock function.
func (l *NonceLocker) Lock(addr common.Address) (unlock func()) {
	l.mu.Lock()
	m, ok := l.locks[addr]
	if !ok {
		m = &sync.Mutex{}
		l.locks[addr] = m
	}
	l.mu.Unlock()

	m.Lock()
	var once sync.Once
	return func() { once.Do(m.Unlock) }
}

// TxRequest describes a transaction to be signed with an Organization key.
type TxRequest struct {
	// To is the destination contract; nil deploys a contract with Data as init code.
	To *common.Address
	// Data is the ABI-encoded call data (or contract creation bytecode).
	Data []byte
	// Value is the wei value to transfer (nil means zero).
	Value *big.Int
	// GasLimit overrides gas estimation when non-zero.
	GasLimit uint64
}

// SendTransaction signs req offline with key as a zero-gas EIP-155 LegacyTx and
// broadcasts it via eth_sendRawTransaction. The per-address nonce lock is held
// from the pending nonce lookup through broadcast and released before returning,
// so callers poll for receipts (WaitMined) without blocking other senders.
func (c *Client) SendTransaction(ctx context.Context, key *ecdsa.PrivateKey, req TxRequest) (*types.Transaction, error) {
	if key == nil {
		return nil, fmt.Errorf("%w: nil private key", domain.ErrValidation)
	}
	from := crypto.PubkeyToAddress(key.PublicKey)

	chainID, err := c.getOrFetchChainID(ctx)
	if err != nil {
		return nil, err
	}

	value := new(big.Int)
	if req.Value != nil {
		if req.Value.Sign() < 0 {
			return nil, fmt.Errorf("%w: negative transaction value", domain.ErrValidation)
		}
		value.Set(req.Value)
	}

	unlock := c.nonces.Lock(from)
	defer unlock()

	nonce, err := c.PendingNonceAt(ctx, from)
	if err != nil {
		return nil, err
	}

	gasLimit := req.GasLimit
	if gasLimit == 0 {
		gasLimit, err = c.estimateWithHeadroom(ctx, CallMsg{
			From:     from,
			To:       req.To,
			Data:     req.Data,
			Value:    value,
			GasPrice: new(big.Int),
		})
		if err != nil {
			return nil, err
		}
	}

	signedTx, err := types.SignNewTx(key, types.NewEIP155Signer(chainID), &types.LegacyTx{
		Nonce:    nonce,
		GasPrice: new(big.Int), // zero-gas Besu network
		Gas:      gasLimit,
		To:       req.To,
		Value:    value,
		Data:     bytes.Clone(req.Data),
	})
	if err != nil {
		return nil, fmt.Errorf("sign transaction: %w", err)
	}

	rawTx, err := signedTx.MarshalBinary()
	if err != nil {
		return nil, fmt.Errorf("encode signed transaction: %w", err)
	}

	var txHash common.Hash
	if err := c.rpc.CallContext(ctx, &txHash, "eth_sendRawTransaction", hexutil.Encode(rawTx)); err != nil {
		return nil, fmt.Errorf("eth_sendRawTransaction(nonce %d from %s): %w", nonce, from.Hex(), c.classifyRPCError(err))
	}
	if txHash != (common.Hash{}) && txHash != signedTx.Hash() {
		return nil, fmt.Errorf("eth_sendRawTransaction returned hash %s, expected %s", txHash.Hex(), signedTx.Hash().Hex())
	}

	// Track the sent tx's call context so WaitMined can replay reverts even on nodes
	// that do not support eth_getTransactionByHash in the same way.
	c.recordSentTx(signedTx.Hash(), from, req.To, req.Data, value, gasLimit)

	// Release the nonce lock before the caller polls for a receipt.
	unlock()
	return signedTx, nil
}

// SendTransactionHex is SendTransaction using a hex-encoded private key.
func (c *Client) SendTransactionHex(ctx context.Context, privateKeyHex string, req TxRequest) (*types.Transaction, error) {
	key, _, err := ParsePrivateKey(privateKeyHex)
	if err != nil {
		return nil, err
	}
	return c.SendTransaction(ctx, key, req)
}

// Transact signs and broadcasts req (releasing the nonce lock) and then waits for
// its receipt. Reverted transactions return the receipt along with an error
// wrapping domain.ErrExecutionReverted.
func (c *Client) Transact(ctx context.Context, privateKeyHex string, req TxRequest) (*types.Receipt, error) {
	tx, err := c.SendTransactionHex(ctx, privateKeyHex, req)
	if err != nil {
		return nil, err
	}
	return c.WaitMined(ctx, tx.Hash())
}

// DeployContract signs and broadcasts a contract creation transaction with the
// given init code (bytecode + packed constructor args) and waits for the receipt,
// whose ContractAddress holds the deployed address.
func (c *Client) DeployContract(ctx context.Context, privateKeyHex string, initCode []byte) (*types.Receipt, error) {
	if len(initCode) == 0 {
		return nil, fmt.Errorf("%w: empty contract init code", domain.ErrValidation)
	}
	receipt, err := c.Transact(ctx, privateKeyHex, TxRequest{Data: initCode})
	if err != nil {
		return receipt, err
	}
	if receipt.ContractAddress == (common.Address{}) {
		return receipt, fmt.Errorf("deploy receipt %s missing contractAddress", receipt.TxHash.Hex())
	}
	return receipt, nil
}

// estimateWithHeadroom estimates gas for msg and adds 20% headroom. EVM reverts are
// surfaced as domain.ErrExecutionReverted; other estimation failures (e.g. RPC
// method unsupported) fall back to a safe default limit.
func (c *Client) estimateWithHeadroom(ctx context.Context, msg CallMsg) (uint64, error) {
	gas, err := c.EstimateGas(ctx, msg)
	if err != nil {
		if errors.Is(err, domain.ErrExecutionReverted) ||
			errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, err
		}
		if msg.To == nil {
			return c.deployGasLimit, nil
		}
		return c.callGasLimit, nil
	}
	return addGasHeadroom(gas), nil
}

func addGasHeadroom(gas uint64) uint64 {
	padded := gas + gas/5
	if padded < 21_000 {
		padded = 21_000
	}
	return padded
}

type rpcReceipt struct {
	TxHash            common.Hash     `json:"transactionHash"`
	TxIndex           *hexutil.Uint   `json:"transactionIndex"`
	BlockHash         common.Hash     `json:"blockHash"`
	BlockNumber       *hexutil.Big    `json:"blockNumber"`
	ContractAddress   *common.Address `json:"contractAddress"`
	CumulativeGasUsed *hexutil.Uint64 `json:"cumulativeGasUsed"`
	GasUsed           *hexutil.Uint64 `json:"gasUsed"`
	EffectiveGasPrice *hexutil.Big    `json:"effectiveGasPrice"`
	Status            *hexutil.Uint64 `json:"status"`
	Logs              []rpcLog        `json:"logs"`
	RevertReason      *string         `json:"revertReason"`
}

func (r *rpcReceipt) toTypesReceipt() *types.Receipt {
	out := &types.Receipt{
		TxHash:    r.TxHash,
		BlockHash: r.BlockHash,
		Logs:      make([]*types.Log, 0, len(r.Logs)),
	}
	if r.TxIndex != nil {
		out.TransactionIndex = uint(*r.TxIndex)
	}
	if r.BlockNumber != nil {
		out.BlockNumber = new(big.Int).Set(r.BlockNumber.ToInt())
	}
	if r.ContractAddress != nil {
		out.ContractAddress = *r.ContractAddress
	}
	if r.CumulativeGasUsed != nil {
		out.CumulativeGasUsed = uint64(*r.CumulativeGasUsed)
	}
	if r.GasUsed != nil {
		out.GasUsed = uint64(*r.GasUsed)
	}
	if r.EffectiveGasPrice != nil {
		out.EffectiveGasPrice = new(big.Int).Set(r.EffectiveGasPrice.ToInt())
	}
	if r.Status != nil {
		out.Status = uint64(*r.Status)
	} else {
		out.Status = types.ReceiptStatusSuccessful
	}
	for _, l := range r.Logs {
		lg := l.toTypesLog()
		out.Logs = append(out.Logs, &lg)
	}
	return out
}

// TransactionReceipt queries eth_getTransactionReceipt, returning (nil, nil) when
// the transaction is not yet mined.
func (c *Client) TransactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	var raw *rpcReceipt
	if err := c.rpc.CallContext(ctx, &raw, "eth_getTransactionReceipt", txHash); err != nil {
		return nil, fmt.Errorf("eth_getTransactionReceipt(%s): %w", txHash.Hex(), err)
	}
	if raw == nil || raw.BlockNumber == nil {
		return nil, nil
	}
	return raw.toTypesReceipt(), nil
}

// WaitMined polls eth_getTransactionReceipt until txHash is mined, the context is
// done, or the configured receipt timeout elapses. When the receipt reports
// status 0, the failed call is replayed via eth_call at the receipt's block to
// recover and decode revert data; the receipt is returned along with an error
// wrapping domain.ErrExecutionReverted.
func (c *Client) WaitMined(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	waitCtx, cancel := context.WithTimeout(ctx, c.receiptTimeout)
	defer cancel()

	ticker := time.NewTicker(c.receiptPollInterval)
	defer ticker.Stop()

	for {
		receipt, err := c.TransactionReceipt(waitCtx, txHash)
		if err != nil {
			return nil, err
		}
		if receipt != nil {
			if receipt.Status == types.ReceiptStatusFailed {
				return receipt, c.explainFailedReceipt(waitCtx, receipt)
			}
			return receipt, nil
		}

		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("wait for receipt %s: %w", txHash.Hex(), waitCtx.Err())
		case <-ticker.C:
		}
	}
}

type rpcTransaction struct {
	From  common.Address  `json:"from"`
	To    *common.Address `json:"to"`
	Input hexutil.Bytes   `json:"input"`
	Gas   *hexutil.Uint64 `json:"gas"`
	Value *hexutil.Big    `json:"value"`
}

// explainFailedReceipt replays a failed transaction via eth_call at the receipt's
// block number and decodes any revert data into domain.ErrExecutionReverted.
func (c *Client) explainFailedReceipt(ctx context.Context, receipt *types.Receipt) error {
	base := fmt.Errorf("%w: transaction %s failed in block %v (status 0)",
		domain.ErrExecutionReverted, receipt.TxHash.Hex(), receipt.BlockNumber)

	var msg CallMsg
	if tracked, ok := c.sentTxCall(receipt.TxHash); ok {
		msg = tracked
	} else {
		var tx *rpcTransaction
		if err := c.rpc.CallContext(ctx, &tx, "eth_getTransactionByHash", receipt.TxHash); err != nil || tx == nil {
			// Can't get details, so just return the base error
			return base
		}
		msg = CallMsg{
			From:     tx.From,
			To:       tx.To,
			Data:     tx.Input,
			GasPrice: new(big.Int),
		}
		if tx.Gas != nil {
			msg.Gas = uint64(*tx.Gas)
		}
		if tx.Value != nil {
			msg.Value = tx.Value.ToInt()
		}
	}

	_, replayErr := c.CallContractAt(ctx, msg, receipt.BlockNumber)
	if replayErr != nil && errors.Is(replayErr, domain.ErrExecutionReverted) {
		return fmt.Errorf("transaction %s: %w", receipt.TxHash.Hex(), replayErr)
	}
	return base
}
