package eth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// RPCCaller executes JSON-RPC requests. Satisfied by *rpc.Client from go-ethereum/rpc.
type RPCCaller interface {
	CallContext(ctx context.Context, result any, method string, args ...any) error
}

var _ RPCCaller = (*rpc.Client)(nil)

// CallMsg aliases ethereum.CallMsg for gas estimation and read-only eth_call invocations.
type CallMsg = ethereum.CallMsg

// BlockHeader contains the block number, hash, and Unix timestamp returned by eth_getBlockByNumber.
type BlockHeader struct {
	Number    uint64
	Timestamp uint64
	Hash      common.Hash
}

// Time returns the block's Unix timestamp as a UTC time.Time.
func (h BlockHeader) Time() time.Time {
	return time.Unix(int64(h.Timestamp), 0).UTC()
}

const (
	defaultReceiptPollInterval = 250 * time.Millisecond
	defaultReceiptTimeout      = 60 * time.Second
	defaultDeployGasLimit      = 3_000_000
	defaultCallGasLimit        = 500_000
	defaultApproveGasLimit     = 100_000
	defaultTokenCallGasLimit   = 250_000
	maxTrackedSentTxs          = 256
)

// Option configures a Client instance.
type Option func(*Client)

// WithRevertDecoder configures a callback (such as domain.ContractCodec.DecodeRevert)
// to decode custom Solidity revert payloads into domain.ErrExecutionReverted.
func WithRevertDecoder(decoder RevertDecoder) Option {
	return func(c *Client) {
		c.revertDecoder = decoder
	}
}

// WithReceiptPollInterval configures the polling cadence used by WaitMined.
func WithReceiptPollInterval(interval time.Duration) Option {
	return func(c *Client) {
		if interval > 0 {
			c.receiptPollInterval = interval
		}
	}
}

// WithReceiptTimeout configures the default upper bound for WaitMined when
// the caller's context does not carry an earlier deadline.
func WithReceiptTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		if timeout > 0 {
			c.receiptTimeout = timeout
		}
	}
}

// WithApproveGasLimit configures the fallback gas limit used for ERC20.approve.
func WithApproveGasLimit(gasLimit uint64) Option {
	return func(c *Client) {
		if gasLimit > 0 {
			c.approveGasLimit = gasLimit
		}
	}
}

// WithTokenCallGasLimit configures the safe gas limit assigned to the follow-up
// token-spending call transaction when ERC-20 allowance is not yet mined.
func WithTokenCallGasLimit(gasLimit uint64) Option {
	return func(c *Client) {
		if gasLimit > 0 {
			c.tokenCallGasLimit = gasLimit
		}
	}
}

// Client wraps an RPCCaller with explicit JSON-RPC primitives, per-address nonce
// locking, zero-gas EIP-155 signing, receipt polling, and unsigned tx builders.
type Client struct {
	rpc       RPCCaller
	rawClient *rpc.Client

	revertDecoder       RevertDecoder
	receiptPollInterval time.Duration
	receiptTimeout      time.Duration
	deployGasLimit      uint64
	callGasLimit        uint64
	approveGasLimit     uint64
	tokenCallGasLimit   uint64

	chainIDMu     sync.Mutex
	cachedChainID *big.Int

	nonces *NonceLocker

	sentTxMu  sync.Mutex
	sentTxMap map[common.Hash]CallMsg
	sentTxOrd []common.Hash
}

// NewClient constructs an Ethereum JSON-RPC Client around caller.
func NewClient(caller RPCCaller, opts ...Option) *Client {
	c := &Client{
		rpc:                 caller,
		receiptPollInterval: defaultReceiptPollInterval,
		receiptTimeout:      defaultReceiptTimeout,
		deployGasLimit:      defaultDeployGasLimit,
		callGasLimit:        defaultCallGasLimit,
		approveGasLimit:     defaultApproveGasLimit,
		tokenCallGasLimit:   defaultTokenCallGasLimit,
		nonces:              NewNonceLocker(),
		sentTxMap:           make(map[common.Hash]CallMsg),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Dial connects to an Ethereum JSON-RPC endpoint (HTTP/WS/IPC) and returns a Client.
func Dial(ctx context.Context, rawURL string, opts ...Option) (*Client, error) {
	rc, err := rpc.DialContext(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("dial ethereum rpc %s: %w", rawURL, err)
	}
	client := NewClient(rc, opts...)
	client.rawClient = rc
	return client, nil
}

// Close closes the underlying RPC connection if opened via Dial.
func (c *Client) Close() {
	if c != nil && c.rawClient != nil {
		c.rawClient.Close()
	}
}

func (c *Client) recordSentTx(hash common.Hash, from common.Address, to *common.Address, data []byte, value *big.Int, gas uint64) {
	c.sentTxMu.Lock()
	defer c.sentTxMu.Unlock()
	if _, exists := c.sentTxMap[hash]; !exists {
		c.sentTxOrd = append(c.sentTxOrd, hash)
		if len(c.sentTxOrd) > maxTrackedSentTxs {
			oldest := c.sentTxOrd[0]
			c.sentTxOrd = c.sentTxOrd[1:]
			delete(c.sentTxMap, oldest)
		}
	}
	var toCopy *common.Address
	if to != nil {
		addr := *to
		toCopy = &addr
	}
	c.sentTxMap[hash] = CallMsg{
		From:     from,
		To:       toCopy,
		Gas:      gas,
		GasPrice: new(big.Int),
		Value:    new(big.Int).Set(value),
		Data:     bytes.Clone(data),
	}
}

func (c *Client) sentTxCall(hash common.Hash) (CallMsg, bool) {
	c.sentTxMu.Lock()
	defer c.sentTxMu.Unlock()
	msg, ok := c.sentTxMap[hash]
	if !ok {
		return CallMsg{}, false
	}
	if msg.Value != nil {
		msg.Value = new(big.Int).Set(msg.Value)
	}
	msg.Data = bytes.Clone(msg.Data)
	return msg, true
}

// ChainID queries eth_chainId and returns the network's chain ID.
func (c *Client) ChainID(ctx context.Context) (*big.Int, error) {
	var raw hexutil.Big
	if err := c.rpc.CallContext(ctx, &raw, "eth_chainId"); err != nil {
		return nil, fmt.Errorf("eth_chainId: %w", err)
	}
	id := new(big.Int).Set(raw.ToInt())
	c.chainIDMu.Lock()
	c.cachedChainID = new(big.Int).Set(id)
	c.chainIDMu.Unlock()
	return id, nil
}

func (c *Client) getOrFetchChainID(ctx context.Context) (*big.Int, error) {
	c.chainIDMu.Lock()
	if c.cachedChainID != nil {
		id := new(big.Int).Set(c.cachedChainID)
		c.chainIDMu.Unlock()
		return id, nil
	}
	c.chainIDMu.Unlock()
	return c.ChainID(ctx)
}

type rpcBlockHeader struct {
	Number    *hexutil.Uint64 `json:"number"`
	Timestamp *hexutil.Uint64 `json:"timestamp"`
	Hash      common.Hash     `json:"hash"`
}

// LatestBlockHeader queries eth_getBlockByNumber("latest", false) for the latest block's
// number and Unix timestamp.
func (c *Client) LatestBlockHeader(ctx context.Context) (BlockHeader, error) {
	var raw *rpcBlockHeader
	if err := c.rpc.CallContext(ctx, &raw, "eth_getBlockByNumber", "latest", false); err != nil {
		return BlockHeader{}, fmt.Errorf("eth_getBlockByNumber(latest): %w", err)
	}
	if raw == nil || raw.Number == nil || raw.Timestamp == nil {
		return BlockHeader{}, errors.New("eth_getBlockByNumber(latest): incomplete or null block header")
	}
	return BlockHeader{
		Number:    uint64(*raw.Number),
		Timestamp: uint64(*raw.Timestamp),
		Hash:      raw.Hash,
	}, nil
}

// CodeAt queries eth_getCode at "latest" and returns the deployed bytecode at addr.
func (c *Client) CodeAt(ctx context.Context, addr common.Address) ([]byte, error) {
	var code hexutil.Bytes
	if err := c.rpc.CallContext(ctx, &code, "eth_getCode", addr, "latest"); err != nil {
		return nil, fmt.Errorf("eth_getCode(%s): %w", addr.Hex(), err)
	}
	return bytes.Clone([]byte(code)), nil
}

// EnsureContractDeployed verifies non-empty EVM bytecode is deployed at addr,
// returning domain.ErrContractNotFound when the code is empty ("0x").
func (c *Client) EnsureContractDeployed(ctx context.Context, addr common.Address) error {
	code, err := c.CodeAt(ctx, addr)
	if err != nil {
		return err
	}
	if len(code) == 0 {
		return fmt.Errorf("%w: %s", domain.ErrContractNotFound, addr.Hex())
	}
	return nil
}

// PendingNonceAt queries eth_getTransactionCount(addr, "pending") for the next
// transaction nonce of addr.
func (c *Client) PendingNonceAt(ctx context.Context, addr common.Address) (uint64, error) {
	var nonce hexutil.Uint64
	if err := c.rpc.CallContext(ctx, &nonce, "eth_getTransactionCount", addr, "pending"); err != nil {
		return 0, fmt.Errorf("eth_getTransactionCount(%s, pending): %w", addr.Hex(), err)
	}
	return uint64(nonce), nil
}

// EstimateGas queries eth_estimateGas for callMsg, classifying EVM revert errors
// via the configured RevertDecoder into domain.ErrExecutionReverted.
func (c *Client) EstimateGas(ctx context.Context, callMsg CallMsg) (uint64, error) {
	var gas hexutil.Uint64
	if err := c.rpc.CallContext(ctx, &gas, "eth_estimateGas", toCallArg(callMsg)); err != nil {
		return 0, c.classifyRPCError(err)
	}
	return uint64(gas), nil
}

// CallContract executes a read-only eth_call against to at "latest", extracting
// and decoding revert data into domain.ErrExecutionReverted on EVM reverts.
func (c *Client) CallContract(ctx context.Context, to common.Address, data []byte) ([]byte, error) {
	target := to
	return c.CallContractAt(ctx, CallMsg{
		To:   &target,
		Data: data,
	}, nil)
}

// CallContractAt executes a read-only eth_call for callMsg at blockNumber
// ("latest" when blockNumber is nil), classifying revert errors into domain.ErrExecutionReverted.
func (c *Client) CallContractAt(ctx context.Context, callMsg CallMsg, blockNumber *big.Int) ([]byte, error) {
	blockArg := "latest"
	if blockNumber != nil {
		blockArg = hexutil.EncodeBig(blockNumber)
	}
	var out hexutil.Bytes
	if err := c.rpc.CallContext(ctx, &out, "eth_call", toCallArg(callMsg), blockArg); err != nil {
		return nil, c.classifyRPCError(err)
	}
	return bytes.Clone([]byte(out)), nil
}

type rpcLog struct {
	Address     common.Address  `json:"address"`
	Topics      []common.Hash   `json:"topics"`
	Data        hexutil.Bytes   `json:"data"`
	BlockNumber *hexutil.Uint64 `json:"blockNumber"`
	TxHash      common.Hash     `json:"transactionHash"`
	TxIndex     *hexutil.Uint   `json:"transactionIndex"`
	BlockHash   common.Hash     `json:"blockHash"`
	Index       *hexutil.Uint   `json:"logIndex"`
	Removed     bool            `json:"removed"`
}

func (l rpcLog) toTypesLog() types.Log {
	out := types.Log{
		Address:   l.Address,
		Topics:    l.Topics,
		Data:      bytes.Clone([]byte(l.Data)),
		TxHash:    l.TxHash,
		BlockHash: l.BlockHash,
		Removed:   l.Removed,
	}
	if l.BlockNumber != nil {
		out.BlockNumber = uint64(*l.BlockNumber)
	}
	if l.TxIndex != nil {
		out.TxIndex = uint(*l.TxIndex)
	}
	if l.Index != nil {
		out.Index = uint(*l.Index)
	}
	return out
}

// FilterLogs queries eth_getLogs for the specified contract addresses, inclusive
// block range [fromBlock, toBlock], and topic positions.
func (c *Client) FilterLogs(
	ctx context.Context,
	addresses []common.Address,
	fromBlock, toBlock uint64,
	topics [][]common.Hash,
) ([]types.Log, error) {
	if fromBlock > toBlock {
		return nil, fmt.Errorf("%w: fromBlock (%d) > toBlock (%d)", domain.ErrValidation, fromBlock, toBlock)
	}

	filter := map[string]any{
		"fromBlock": hexutil.EncodeUint64(fromBlock),
		"toBlock":   hexutil.EncodeUint64(toBlock),
	}
	if len(addresses) > 0 {
		filter["address"] = addresses
	}
	if len(topics) > 0 {
		normalized := make([][]common.Hash, len(topics))
		for i, pos := range topics {
			if len(pos) > 0 {
				normalized[i] = pos
			}
		}
		filter["topics"] = normalized
	}

	var rawLogs []rpcLog
	if err := c.rpc.CallContext(ctx, &rawLogs, "eth_getLogs", filter); err != nil {
		return nil, fmt.Errorf("eth_getLogs: %w", err)
	}

	logs := make([]types.Log, len(rawLogs))
	for i, raw := range rawLogs {
		logs[i] = raw.toTypesLog()
	}
	return logs, nil
}

func toCallArg(msg CallMsg) map[string]any {
	arg := make(map[string]any)
	if msg.From != (common.Address{}) {
		arg["from"] = msg.From
	}
	if msg.To != nil {
		arg["to"] = *msg.To
	}
	if len(msg.Data) > 0 {
		arg["data"] = hexutil.Bytes(msg.Data)
	}
	if msg.Gas > 0 {
		arg["gas"] = hexutil.Uint64(msg.Gas)
	}
	if msg.GasPrice != nil {
		arg["gasPrice"] = (*hexutil.Big)(msg.GasPrice)
	}
	if msg.Value != nil {
		arg["value"] = (*hexutil.Big)(msg.Value)
	}
	return arg
}
