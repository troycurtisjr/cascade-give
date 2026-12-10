package eth

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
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

func (c *Client) lockForAddress(addr common.Address) *sync.Mutex {
	c.nonceMu.Lock()
	mu, ok := c.nonceLocks[addr]
	if !ok {
		mu = &sync.Mutex{}
		c.nonceLocks[addr] = mu
	}
	c.nonceMu.Unlock()
	return mu
}

// TxRequest describes a zero-value transaction to be signed with an Organization key.
// A nil To deploys a contract with Data as init code.
type TxRequest struct {
	To   *common.Address
	Data []byte
}

// sendTransaction signs req offline as a zero-gas EIP-155 LegacyTx and broadcasts
// it via eth_sendRawTransaction. The per-address mutex is held strictly from the
// pending nonce lookup through broadcast and released upon return.
func (c *Client) sendTransaction(ctx context.Context, privateKeyHex string, req TxRequest) (common.Hash, error) {
	key, from, err := ParsePrivateKey(privateKeyHex)
	if err != nil {
		return common.Hash{}, err
	}
	chainID, err := c.ChainID(ctx)
	if err != nil {
		return common.Hash{}, err
	}

	mu := c.lockForAddress(from)
	mu.Lock()
	defer mu.Unlock()

	nonce, err := c.PendingNonceAt(ctx, from)
	if err != nil {
		return common.Hash{}, err
	}

	gasLimit := uint64(callGasLimit)
	if req.To == nil {
		gasLimit = deployGasLimit
	}

	signedTx, err := types.SignNewTx(key, types.NewEIP155Signer(chainID), &types.LegacyTx{
		Nonce:    nonce,
		GasPrice: new(big.Int), // zero-gas Besu network
		Gas:      gasLimit,
		To:       req.To,
		Value:    new(big.Int),
		Data:     req.Data,
	})
	if err != nil {
		return common.Hash{}, fmt.Errorf("sign transaction: %w", err)
	}

	rawTx, err := signedTx.MarshalBinary()
	if err != nil {
		return common.Hash{}, fmt.Errorf("encode signed transaction: %w", err)
	}

	var txHash common.Hash
	if err := c.rpc.CallContext(ctx, &txHash, "eth_sendRawTransaction", hexutil.Encode(rawTx)); err != nil {
		return common.Hash{}, fmt.Errorf("eth_sendRawTransaction(nonce %d from %s): %w", nonce, from.Hex(), c.classifyRPCError(err))
	}
	return signedTx.Hash(), nil
}

// Transact signs and broadcasts req (releasing the per-address nonce lock) and
// then polls for its receipt. Reverted transactions return the receipt along with
// an error wrapping domain.ErrExecutionReverted.
func (c *Client) Transact(ctx context.Context, privateKeyHex string, req TxRequest) (*types.Receipt, error) {
	txHash, err := c.sendTransaction(ctx, privateKeyHex, req)
	if err != nil {
		return nil, err
	}
	return c.WaitMined(ctx, txHash)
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

type rpcReceipt struct {
	TxHash          common.Hash     `json:"transactionHash"`
	BlockHash       common.Hash     `json:"blockHash"`
	BlockNumber     *hexutil.Big    `json:"blockNumber"`
	ContractAddress *common.Address `json:"contractAddress"`
	GasUsed         *hexutil.Uint64 `json:"gasUsed"`
	Status          *hexutil.Uint64 `json:"status"`
	Logs            []rpcLog        `json:"logs"`
}

func (r *rpcReceipt) toTypesReceipt() *types.Receipt {
	out := &types.Receipt{
		TxHash:      r.TxHash,
		BlockHash:   r.BlockHash,
		BlockNumber: r.BlockNumber.ToInt(),
		Status:      types.ReceiptStatusSuccessful,
		Logs:        make([]*types.Log, len(r.Logs)),
	}
	if r.ContractAddress != nil {
		out.ContractAddress = *r.ContractAddress
	}
	if r.GasUsed != nil {
		out.GasUsed = uint64(*r.GasUsed)
	}
	if r.Status != nil {
		out.Status = uint64(*r.Status)
	}
	for i, l := range r.Logs {
		lg := l.toTypesLog()
		out.Logs[i] = &lg
	}
	return out
}

func (c *Client) transactionReceipt(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	var raw *rpcReceipt
	if err := c.rpc.CallContext(ctx, &raw, "eth_getTransactionReceipt", txHash); err != nil {
		return nil, fmt.Errorf("eth_getTransactionReceipt(%s): %w", txHash.Hex(), err)
	}
	if raw == nil || raw.BlockNumber == nil {
		return nil, nil
	}
	return raw.toTypesReceipt(), nil
}

// WaitMined polls eth_getTransactionReceipt until txHash is mined or the context
// expires. Failed receipts (status 0) return the receipt along with an error
// wrapping domain.ErrExecutionReverted.
func (c *Client) WaitMined(ctx context.Context, txHash common.Hash) (*types.Receipt, error) {
	waitCtx, cancel := context.WithTimeout(ctx, receiptTimeout)
	defer cancel()

	ticker := time.NewTicker(receiptPollInterval)
	defer ticker.Stop()

	for {
		receipt, err := c.transactionReceipt(waitCtx, txHash)
		if err != nil {
			return nil, err
		}
		if receipt != nil {
			if receipt.Status == types.ReceiptStatusFailed {
				return receipt, fmt.Errorf("%w: transaction %s failed in block %v (status 0)",
					domain.ErrExecutionReverted, txHash.Hex(), receipt.BlockNumber)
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
