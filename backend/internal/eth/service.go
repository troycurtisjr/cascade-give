package eth

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
)

const defaultReceiptPollInterval = 200 * time.Millisecond

// ErrExecutionReverted indicates that EVM execution reverted during gas estimation, call, or mined execution.
var ErrExecutionReverted = errors.New("execution reverted")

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

type txParams struct {
	from  common.Address
	to    *common.Address
	value *big.Int
	data  []byte
}

type estimateGasArgs struct {
	From     string `json:"from"`
	To       string `json:"to,omitempty"`
	GasPrice string `json:"gasPrice,omitempty"`
	Value    string `json:"value,omitempty"`
	Data     string `json:"data,omitempty"`
}

type callArgs struct {
	To   string `json:"to"`
	Data string `json:"data"`
}

type rpcLog struct {
	Address common.Address `json:"address"`
	Topics  []common.Hash  `json:"topics"`
	Data    hexutil.Bytes  `json:"data"`
}

type rpcTransactionReceipt struct {
	TransactionHash common.Hash     `json:"transactionHash"`
	ContractAddress *common.Address `json:"contractAddress"`
	BlockNumber     hexutil.Uint64  `json:"blockNumber"`
	GasUsed         hexutil.Uint64  `json:"gasUsed"`
	Status          hexutil.Uint64  `json:"status"`
	Logs            []rpcLog        `json:"logs"`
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

// Service creates, signs, RLP-encodes, broadcasts, and confirms Ethereum transactions
// and contract interactions using explicit JSON-RPC primitives.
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

	to := req.To
	receipt, err := s.executeTransaction(ctx, txParams{
		from:  req.From,
		to:    &to,
		value: req.Value,
	})
	if err != nil {
		return nil, err
	}

	return &TransferResult{
		TransactionHash: receipt.TransactionHash,
		From:            req.From,
		To:              req.To,
		Value:           new(big.Int).Set(req.Value),
		BlockNumber:     uint64(receipt.BlockNumber),
		GasUsed:         uint64(receipt.GasUsed),
	}, nil
}

func (s *Service) executeTransaction(ctx context.Context, params txParams) (*rpcTransactionReceipt, error) {
	privKey, unlock, err := s.keyStore.Acquire(params.from)
	if err != nil {
		return nil, err
	}

	txHashHex, err := s.buildSignAndSend(ctx, privKey, params)
	unlock()
	if err != nil {
		return nil, err
	}

	txHash := common.HexToHash(txHashHex)
	receipt, err := s.waitForReceipt(ctx, txHash)
	if err != nil {
		return nil, err
	}
	if receipt.TransactionHash == (common.Hash{}) {
		receipt.TransactionHash = txHash
	}
	if uint64(receipt.Status) != types.ReceiptStatusSuccessful {
		return nil, fmt.Errorf("%w: tx %s", ErrExecutionReverted, txHash.Hex())
	}
	return receipt, nil
}

func (s *Service) buildSignAndSend(ctx context.Context, privKey *ecdsa.PrivateKey, params txParams) (string, error) {
	chainID, err := s.getChainID(ctx)
	if err != nil {
		return "", fmt.Errorf("eth_chainId: %w", err)
	}

	var rawNonce hexutil.Uint64
	if err := s.rpcCall(ctx, &rawNonce, "eth_getTransactionCount", params.from.Hex(), "pending"); err != nil {
		return "", fmt.Errorf("eth_getTransactionCount: %w", err)
	}

	var rawGasPrice hexutil.Big
	if err := s.rpcCall(ctx, &rawGasPrice, "eth_gasPrice"); err != nil {
		return "", fmt.Errorf("eth_gasPrice: %w", err)
	}

	estArgs := estimateGasArgs{
		From:     params.from.Hex(),
		GasPrice: rawGasPrice.String(),
	}
	if params.to != nil {
		estArgs.To = params.to.Hex()
	}
	if params.value != nil && params.value.Sign() > 0 {
		estArgs.Value = hexutil.EncodeBig(params.value)
	}
	if len(params.data) > 0 {
		estArgs.Data = hexutil.Encode(params.data)
	}

	var rawGasLimit hexutil.Uint64
	if err := s.rpcCall(ctx, &rawGasLimit, "eth_estimateGas", estArgs, "latest"); err != nil {
		return "", classifyRPCError("eth_estimateGas", err)
	}

	txValue := new(big.Int)
	if params.value != nil {
		txValue.Set(params.value)
	}

	var toPtr *common.Address
	if params.to != nil {
		toCopy := *params.to
		toPtr = &toCopy
	}

	tx := types.NewTx(&types.LegacyTx{
		Nonce:    uint64(rawNonce),
		GasPrice: rawGasPrice.ToInt(),
		Gas:      uint64(rawGasLimit),
		To:       toPtr,
		Value:    txValue,
		Data:     params.data,
	})

	return s.signAndSendTxn(ctx, tx, chainID, params.from, privKey)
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

func classifyRPCError(op string, err error) error {
	var dataErr rpc.DataError
	if errors.As(err, &dataErr) {
		if rawStr, ok := dataErr.ErrorData().(string); ok {
			if rawBytes, decErr := hexutil.Decode(rawStr); decErr == nil {
				if reason := contracts.FormatRevertData(rawBytes); reason != "" {
					return fmt.Errorf("%s: %w: %s", op, ErrExecutionReverted, reason)
				}
			}
		}
	}

	var rpcErr rpc.Error
	isRevertCode := errors.As(err, &rpcErr) && rpcErr.ErrorCode() == 3
	if isRevertCode || strings.Contains(strings.ToLower(err.Error()), "revert") {
		return fmt.Errorf("%s: %w (%v)", op, ErrExecutionReverted, err)
	}

	return fmt.Errorf("%s: %w", op, err)
}
