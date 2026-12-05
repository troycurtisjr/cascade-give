package eth

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

const defaultReceiptPollInterval = 200 * time.Millisecond

// ErrTransactionReverted indicates that the transaction was mined with a failed status.
var ErrTransactionReverted = errors.New("transaction reverted")

// RPCCaller defines the low-level JSON-RPC call primitive (implemented by *rpc.Client).
type RPCCaller interface {
	CallContext(ctx context.Context, result any, method string, args ...any) error
}

// TransferRequest specifies the parameters for an ETH value transfer.
type TransferRequest struct {
	From  common.Address
	To    common.Address
	Value *big.Int
}

// TransferResult contains details of a mined ETH transfer.
type TransferResult struct {
	TransactionHash common.Hash
	From            common.Address
	To              common.Address
	Value           *big.Int
	BlockNumber     uint64
	GasUsed         uint64
}

type estimateGasArgs struct {
	From     string `json:"from"`
	To       string `json:"to"`
	GasPrice string `json:"gasPrice,omitempty"`
	Value    string `json:"value"`
}

type rpcTransactionReceipt struct {
	TransactionHash common.Hash    `json:"transactionHash"`
	BlockNumber     hexutil.Uint64 `json:"blockNumber"`
	GasUsed         hexutil.Uint64 `json:"gasUsed"`
	Status          hexutil.Uint64 `json:"status"`
}

// ServiceOption customizes a Service instance.
type ServiceOption func(*Service)

// WithPollInterval overrides the receipt polling interval.
func WithPollInterval(d time.Duration) ServiceOption {
	return func(s *Service) {
		if d > 0 {
			s.pollInterval = d
		}
	}
}

// WithLogger sets a structured logger for transaction signing and RPC diagnostics.
func WithLogger(logger *slog.Logger) ServiceOption {
	return func(s *Service) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// Service creates, signs, RLP-encodes, broadcasts, and confirms Ethereum value transfers
// using explicit JSON-RPC primitives.
type Service struct {
	rpc          RPCCaller
	keyStore     *KeyStore
	logger       *slog.Logger
	pollInterval time.Duration

	chainIDMu sync.Mutex
	chainID   *big.Int
}

// NewService constructs a Service backed by the given RPCCaller and KeyStore.
func NewService(rpcCaller RPCCaller, keyStore *KeyStore, opts ...ServiceOption) *Service {
	s := &Service{
		rpc:          rpcCaller,
		keyStore:     keyStore,
		logger:       slog.Default(),
		pollInterval: defaultReceiptPollInterval,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Transfer builds an EIP-155 transaction from req.From to req.To, signs and RLP-encodes it,
// broadcasts via eth_sendRawTransaction, and polls eth_getTransactionReceipt until mined.
func (s *Service) Transfer(ctx context.Context, req TransferRequest) (*TransferResult, error) {
	if req.Value == nil || req.Value.Sign() <= 0 {
		return nil, errors.New("transfer value must be positive")
	}

	privKey, unlock, err := s.keyStore.Acquire(req.From)
	if err != nil {
		return nil, err
	}

	txHashHex, err := s.buildSignAndSend(ctx, privKey, req)
	unlock()
	if err != nil {
		return nil, err
	}

	txHash := common.HexToHash(txHashHex)
	receipt, err := s.waitForReceipt(ctx, txHash)
	if err != nil {
		return nil, err
	}
	if uint64(receipt.Status) != types.ReceiptStatusSuccessful {
		return nil, fmt.Errorf("%w: tx %s", ErrTransactionReverted, txHash.Hex())
	}

	return &TransferResult{
		TransactionHash: txHash,
		From:            req.From,
		To:              req.To,
		Value:           new(big.Int).Set(req.Value),
		BlockNumber:     uint64(receipt.BlockNumber),
		GasUsed:         uint64(receipt.GasUsed),
	}, nil
}

func (s *Service) buildSignAndSend(ctx context.Context, privKey *ecdsa.PrivateKey, req TransferRequest) (string, error) {
	chainID, err := s.getChainID(ctx)
	if err != nil {
		return "", fmt.Errorf("eth_chainId: %w", err)
	}

	var rawNonce hexutil.Uint64
	if err := s.rpcCall(ctx, &rawNonce, "eth_getTransactionCount", req.From.Hex(), "pending"); err != nil {
		return "", fmt.Errorf("eth_getTransactionCount: %w", err)
	}

	var rawGasPrice hexutil.Big
	if err := s.rpcCall(ctx, &rawGasPrice, "eth_gasPrice"); err != nil {
		return "", fmt.Errorf("eth_gasPrice: %w", err)
	}

	var rawGasLimit hexutil.Uint64
	err = s.rpcCall(ctx, &rawGasLimit, "eth_estimateGas", estimateGasArgs{
		From:     req.From.Hex(),
		To:       req.To.Hex(),
		GasPrice: rawGasPrice.String(),
		Value:    hexutil.EncodeBig(req.Value),
	})
	if err != nil {
		return "", fmt.Errorf("eth_estimateGas: %w", err)
	}

	to := req.To
	tx := types.NewTx(&types.LegacyTx{
		Nonce:    uint64(rawNonce),
		GasPrice: rawGasPrice.ToInt(),
		Gas:      uint64(rawGasLimit),
		To:       &to,
		Value:    req.Value,
	})

	return s.signAndSendTxn(ctx, tx, chainID, req.From, privKey)
}

func (s *Service) signAndSendTxn(
	ctx context.Context,
	tx *types.Transaction,
	chainID *big.Int,
	account common.Address,
	privKey *ecdsa.PrivateKey,
) (string, error) {
	signer := types.NewEIP155Signer(chainID)
	signedTx, err := types.SignTx(tx, signer, privKey)
	if err != nil {
		return "", fmt.Errorf("sign transaction: %w", err)
	}

	from, err := types.Sender(signer, signedTx)
	if err != nil {
		return "", fmt.Errorf("recover sender from signed transaction: %w", err)
	}
	s.logger.DebugContext(ctx, "TX signed",
		"chain_id", chainID.String(),
		"from", from.Hex(),
		"nonce", signedTx.Nonce(),
	)
	if from != account {
		return "", fmt.Errorf("EIP155 signing failed - Account=%s From=%s", account.Hex(), from.Hex())
	}

	data, err := rlp.EncodeToBytes(signedTx)
	if err != nil {
		return "", fmt.Errorf("failed to RLP encode: %w", err)
	}

	var txHash string
	if err := s.rpcCall(ctx, &txHash, "eth_sendRawTransaction", "0x"+hex.EncodeToString(data)); err != nil {
		return txHash, fmt.Errorf("eth_sendRawTransaction: %w", err)
	}
	return txHash, nil
}

func (s *Service) getChainID(ctx context.Context) (*big.Int, error) {
	s.chainIDMu.Lock()
	defer s.chainIDMu.Unlock()

	if s.chainID != nil {
		return new(big.Int).Set(s.chainID), nil
	}

	var rawChainID hexutil.Big
	if err := s.rpcCall(ctx, &rawChainID, "eth_chainId"); err != nil {
		return nil, err
	}
	id := rawChainID.ToInt()
	s.chainID = new(big.Int).Set(id)
	return id, nil
}

func (s *Service) waitForReceipt(ctx context.Context, txHash common.Hash) (*rpcTransactionReceipt, error) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		var receipt *rpcTransactionReceipt
		err := s.rpcCall(ctx, &receipt, "eth_getTransactionReceipt", txHash.Hex())
		if err == nil && receipt != nil {
			return receipt, nil
		}
		if err != nil {
			return nil, fmt.Errorf("eth_getTransactionReceipt: %w", err)
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for transaction receipt (%s): %w", txHash.Hex(), ctx.Err())
		case <-ticker.C:
		}
	}
}

func (s *Service) rpcCall(ctx context.Context, result any, method string, args ...any) error {
	return s.rpc.CallContext(ctx, result, method, args...)
}
