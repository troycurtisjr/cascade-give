// Package monitor implements the background chain monitor: batched per-campaign
// Campaign event ingestion, automated post-endTime settlement, and chronological
// cascade attribution driving CampaignImpactNFT minting.
package monitor

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// BlockHeader describes the latest chain block: number, Unix timestamp, and hash.
type BlockHeader struct {
	Number    uint64
	Timestamp uint64
	Hash      common.Hash
}

// Time returns the block's Unix timestamp as a UTC time.Time.
func (h BlockHeader) Time() time.Time {
	return time.Unix(int64(h.Timestamp), 0).UTC()
}

// Chain is the narrow set of chain primitives required by the monitor.
// It is intentionally small so the monitor can be tested with in-memory mocks
// without a live Besu node. A concrete eth-backed implementation is provided
// by Client below.
type Chain interface {
	// LatestBlockHeader returns the latest block header (number and timestamp).
	LatestBlockHeader(ctx context.Context) (BlockHeader, error)

	// FilterLogs returns contract logs for the given addresses and inclusive
	// block range [fromBlock, toBlock] filtered by topic positions.
	FilterLogs(ctx context.Context, addresses []common.Address, fromBlock, toBlock uint64, topics [][]common.Hash) ([]types.Log, error)

	// EnsureContractDeployed verifies non-empty EVM bytecode is deployed at addr,
	// returning domain.ErrContractNotFound when the code is empty ("0x").
	EnsureContractDeployed(ctx context.Context, addr common.Address) error

	// SettleMatchingDonation submits Campaign.settleMatchingDonation(matchingDonor)
	// signed by the organization's key and returns the transaction hash.
	SettleMatchingDonation(ctx context.Context, campaign, matchingDonor, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error)

	// EndCampaign submits Campaign.endCampaign() signed by the organization's key
	// and returns the transaction hash.
	EndCampaign(ctx context.Context, campaign, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error)

	// MintImpactNFT submits CampaignImpactNFT.mint(donor, matchingDonor, impactAmount)
	// signed by the organization's key, parses the ImpactMinted log from the receipt
	// to extract the token ID, and returns (tokenID, txHash, error).
	MintImpactNFT(ctx context.Context, nft, donor, matchingDonor, from common.Address, key *ecdsa.PrivateKey, impactAmount *big.Int) (*big.Int, common.Hash, error)
}

// RPCCaller executes JSON-RPC requests. Satisfied by *rpc.Client from go-ethereum/rpc.
type RPCCaller interface {
	CallContext(ctx context.Context, result any, method string, args ...any) error
}

var _ RPCCaller = (*rpc.Client)(nil)

const (
	defaultReceiptPollInterval = 250 * time.Millisecond
	defaultReceiptTimeout      = 60 * time.Second
	defaultDeployGasLimit      = 3_000_000
	defaultCallGasLimit        = 500_000
	defaultSettleGasLimit      = 300_000
	defaultMintGasLimit        = 300_000
)

// Option configures a Client instance.
type Option func(*Client)

// WithReceiptPollInterval configures the polling cadence used by waitMined.
func WithReceiptPollInterval(interval time.Duration) Option {
	return func(c *Client) {
		if interval > 0 {
			c.receiptPollInterval = interval
		}
	}
}

// WithReceiptTimeout configures the upper bound for receipt polling when the
// caller's context does not carry an earlier deadline.
func WithReceiptTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		if timeout > 0 {
			c.receiptTimeout = timeout
		}
	}
}

// Client wraps an RPCCaller with explicit JSON-RPC primitives, per-address nonce
// locking, zero-gas EIP-155 offline signing, and receipt polling.
type Client struct {
	rpc RPCCaller

	codec          domain.ContractCodec
	chainIDMu      sync.Mutex
	cachedChainID  *big.Int
	receiptPollInterval time.Duration
	receiptTimeout      time.Duration
	deployGasLimit      uint64
	callGasLimit        uint64
	settleGasLimit      uint64
	mintGasLimit        uint64

	nonceMu sync.Mutex
	locks   map[common.Address]*sync.Mutex
}

// NewClient constructs an Ethereum JSON-RPC Client around caller. A ContractCodec
// is required to decode ImpactMinted logs when minting Impact NFTs.
func NewClient(caller RPCCaller, codec domain.ContractCodec, opts ...Option) *Client {
	c := &Client{
		rpc:                 caller,
		codec:               codec,
		receiptPollInterval: defaultReceiptPollInterval,
		receiptTimeout:      defaultReceiptTimeout,
		deployGasLimit:      defaultDeployGasLimit,
		callGasLimit:        defaultCallGasLimit,
		settleGasLimit:      defaultSettleGasLimit,
		mintGasLimit:        defaultMintGasLimit,
		locks:               make(map[common.Address]*sync.Mutex),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// ChainID queries eth_chainId and returns the network's chain ID (cached).
func (c *Client) ChainID(ctx context.Context) (*big.Int, error) {
	c.chainIDMu.Lock()
	if c.cachedChainID != nil {
		id := new(big.Int).Set(c.cachedChainID)
		c.chainIDMu.Unlock()
		return id, nil
	}
	c.chainIDMu.Unlock()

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

type rpcBlockHeader struct {
	Number    *hexutil.Uint64 `json:"number"`
	Timestamp *hexutil.Uint64 `json:"timestamp"`
	Hash      common.Hash     `json:"hash"`
}

// LatestBlockHeader queries eth_getBlockByNumber("latest", false).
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

// CodeAt queries eth_getCode at "latest".
func (c *Client) CodeAt(ctx context.Context, addr common.Address) ([]byte, error) {
	var code hexutil.Bytes
	if err := c.rpc.CallContext(ctx, &code, "eth_getCode", addr, "latest"); err != nil {
		return nil, fmt.Errorf("eth_getCode(%s): %w", addr.Hex(), err)
	}
	return bytes.Clone([]byte(code)), nil
}

// EnsureContractDeployed verifies non-empty EVM bytecode is deployed at addr.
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

// PendingNonceAt queries eth_getTransactionCount(addr, "pending").
func (c *Client) PendingNonceAt(ctx context.Context, addr common.Address) (uint64, error) {
	var nonce hexutil.Uint64
	if err := c.rpc.CallContext(ctx, &nonce, "eth_getTransactionCount", addr, "pending"); err != nil {
		return 0, fmt.Errorf("eth_getTransactionCount(%s, pending): %w", addr.Hex(), err)
	}
	return uint64(nonce), nil
}

// lockForAddress returns a per-address mutex, creating it on first use.
func (c *Client) lockForAddress(addr common.Address) *sync.Mutex {
	c.nonceMu.Lock()
	mu, ok := c.locks[addr]
	if !ok {
		mu = &sync.Mutex{}
		c.locks[addr] = mu
	}
	c.nonceMu.Unlock()
	return mu
}

// signAndSend builds a zero-gas LegacyTx, signs it with an EIP-155 signer using
// the organization's key, holds the per-address mutex from pending nonce lookup
// through eth_sendRawTransaction (released before receipt polling), and returns
// the transaction hash.
func (c *Client) signAndSend(ctx context.Context, from common.Address, key *ecdsa.PrivateKey, gasLimit uint64, to common.Address, data []byte) (common.Hash, error) {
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

	tx := types.NewTransaction(nonce, to, new(big.Int), gasLimit, new(big.Int), bytes.Clone(data))
	signer := types.NewEIP155Signer(chainID)
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		return common.Hash{}, fmt.Errorf("sign tx: %w", err)
	}

	raw, err := rlp.EncodeToBytes(signed)
	if err != nil {
		return common.Hash{}, fmt.Errorf("rlp encode tx: %w", err)
	}

	var txHash common.Hash
	if err := c.rpc.CallContext(ctx, &txHash, "eth_sendRawTransaction", hexutil.Encode(raw)); err != nil {
		return common.Hash{}, fmt.Errorf("eth_sendRawTransaction: %w", err)
	}

	// Mutex released here (defer), before receipt polling below.
	if err := c.waitMined(ctx, txHash); err != nil {
		return txHash, err
	}
	return txHash, nil
}

type rpcReceipt struct {
	TransactionHash common.Hash    `json:"transactionHash"`
	BlockNumber     *hexutil.Uint64 `json:"blockNumber"`
	Status          *hexutil.Uint64 `json:"status"`
	Logs            []rpcLog       `json:"logs"`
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

// waitMined polls eth_getTransactionReceipt until the transaction is mined or
// the context/caller deadline expires.
func (c *Client) waitMined(ctx context.Context, txHash common.Hash) error {
	deadline := time.Now().Add(c.receiptTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ticker := time.NewTicker(c.receiptPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			var raw *rpcReceipt
			if err := c.rpc.CallContext(ctx, &raw, "eth_getTransactionReceipt", txHash); err != nil {
				continue
			}
			if raw == nil {
				continue
			}
			if raw.BlockNumber != nil {
				return nil // mined
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("receipt not mined before deadline for tx %s", txHash.Hex())
			}
		}
	}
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

// SettleMatchingDonation submits Campaign.settleMatchingDonation(matchingDonor).
func (c *Client) SettleMatchingDonation(ctx context.Context, campaign, matchingDonor, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error) {
	if err := c.EnsureContractDeployed(ctx, campaign); err != nil {
		return common.Hash{}, err
	}
	data, err := c.codec.PackSettleMatchingDonation(matchingDonor)
	if err != nil {
		return common.Hash{}, fmt.Errorf("pack settleMatchingDonation: %w", err)
	}
	return c.signAndSend(ctx, from, key, c.settleGasLimit, campaign, data)
}

// EndCampaign submits Campaign.endCampaign().
func (c *Client) EndCampaign(ctx context.Context, campaign, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error) {
	if err := c.EnsureContractDeployed(ctx, campaign); err != nil {
		return common.Hash{}, err
	}
	data, err := c.codec.PackEndCampaign()
	if err != nil {
		return common.Hash{}, fmt.Errorf("pack endCampaign: %w", err)
	}
	return c.signAndSend(ctx, from, key, c.settleGasLimit, campaign, data)
}

// MintImpactNFT submits CampaignImpactNFT.mint(donor, matchingDonor, impactAmount),
// polls the receipt, and parses the ImpactMinted log to extract the token ID.
func (c *Client) MintImpactNFT(ctx context.Context, nft, donor, matchingDonor, from common.Address, key *ecdsa.PrivateKey, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	if err := c.EnsureContractDeployed(ctx, nft); err != nil {
		return nil, common.Hash{}, err
	}
	data, err := c.codec.PackMintImpactNFT(donor, matchingDonor, impactAmount)
	if err != nil {
		return nil, common.Hash{}, fmt.Errorf("pack mintImpactNFT: %w", err)
	}
	txHash, err := c.signAndSend(ctx, from, key, c.mintGasLimit, nft, data)
	if err != nil {
		return nil, txHash, err
	}

	receipt, err := c.receiptFor(ctx, txHash)
	if err != nil {
		return nil, txHash, err
	}
	for _, raw := range receipt.Logs {
		ev, err := c.codec.ParseImpactMinted(raw.toTypesLog())
		if err != nil {
			continue
		}
		if ev.Donor == donor && ev.MatchingDonor == matchingDonor && ev.ImpactAmount.Cmp(impactAmount) == 0 {
			return ev.TokenID, txHash, nil
		}
	}
	return nil, txHash, fmt.Errorf("%w: ImpactMinted log not found for tx %s", domain.ErrNotFound, txHash.Hex())
}

// receiptFor polls until a receipt is available and returns it.
func (c *Client) receiptFor(ctx context.Context, txHash common.Hash) (*rpcReceipt, error) {
	deadline := time.Now().Add(c.receiptTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ticker := time.NewTicker(c.receiptPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			var raw *rpcReceipt
			if err := c.rpc.CallContext(ctx, &raw, "eth_getTransactionReceipt", txHash); err != nil || raw == nil {
				continue
			}
			if raw.BlockNumber != nil {
				return raw, nil
			}
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("receipt not mined before deadline for tx %s", txHash.Hex())
			}
		}
	}
}
