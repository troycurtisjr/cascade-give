package eth

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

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

// BlockHeader contains the block number, hash, and Unix timestamp returned by eth_getBlockByNumber.
type BlockHeader struct {
	Number    uint64
	Timestamp uint64
	Hash      common.Hash
}

const (
	receiptPollInterval = 250 * time.Millisecond
	receiptTimeout      = 60 * time.Second
	deployGasLimit      = 3_000_000
	callGasLimit        = 500_000
	approveGasLimit     = 100_000
	tokenCallGasLimit   = 250_000
)

// Client wraps an RPCCaller with explicit JSON-RPC primitives, per-address nonce
// locking, zero-gas EIP-155 signing, receipt polling, and unsigned tx builders.
type Client struct {
	rpc           RPCCaller
	rawClient     *rpc.Client
	revertDecoder func([]byte) error

	nonceMu    sync.Mutex
	nonceLocks map[common.Address]*sync.Mutex
}

// NewClient constructs an Ethereum JSON-RPC Client around caller. An optional
// revertDecoder (such as domain.ContractCodec.DecodeRevert) decodes custom
// Solidity revert payloads into domain.ErrExecutionReverted.
func NewClient(caller RPCCaller, revertDecoder func([]byte) error) *Client {
	return &Client{
		rpc:           caller,
		revertDecoder: revertDecoder,
		nonceLocks:    make(map[common.Address]*sync.Mutex),
	}
}

// Dial connects to an Ethereum JSON-RPC endpoint (HTTP/WS/IPC) and returns a Client.
func Dial(ctx context.Context, rawURL string) (*Client, error) {
	rc, err := rpc.DialContext(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("dial ethereum rpc %s: %w", rawURL, err)
	}
	client := NewClient(rc, nil)
	client.rawClient = rc
	return client, nil
}

// Close closes the underlying RPC connection if opened via Dial.
func (c *Client) Close() {
	if c != nil && c.rawClient != nil {
		c.rawClient.Close()
	}
}

// ChainID queries eth_chainId and returns the network's chain ID.
func (c *Client) ChainID(ctx context.Context) (*big.Int, error) {
	var raw hexutil.Big
	if err := c.rpc.CallContext(ctx, &raw, "eth_chainId"); err != nil {
		return nil, fmt.Errorf("eth_chainId: %w", err)
	}
	return raw.ToInt(), nil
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
	return []byte(code), nil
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

// CallContract executes a read-only eth_call against to at "latest", classifying
// EVM revert errors into domain.ErrExecutionReverted.
func (c *Client) CallContract(ctx context.Context, to common.Address, data []byte) ([]byte, error) {
	arg := map[string]any{
		"to":   to,
		"data": hexutil.Bytes(data),
	}
	var out hexutil.Bytes
	if err := c.rpc.CallContext(ctx, &out, "eth_call", arg, "latest"); err != nil {
		return nil, c.classifyRPCError(err)
	}
	return []byte(out), nil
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
		Data:      []byte(l.Data),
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
