// Package monitor implements the background chain monitor: batched per-campaign
// Campaign event ingestion, automated post-endTime settlement, and chronological
// cascade attribution driving CampaignImpactNFT minting.
package monitor

import (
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
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// BlockHeader describes a chain block's number, Unix timestamp, and hash.
type BlockHeader struct {
	Number    uint64
	Timestamp uint64
	Hash      common.Hash
}

// Chain is the narrow set of chain primitives required by the monitor so it can
// be tested with in-memory mocks without a live Besu node.
type Chain interface {
	LatestBlockHeader(ctx context.Context) (BlockHeader, error)
	FilterLogs(ctx context.Context, addresses []common.Address, fromBlock, toBlock uint64, topics [][]common.Hash) ([]types.Log, error)
	SettleMatchingDonation(ctx context.Context, campaign, matchingDonor common.Address, key *ecdsa.PrivateKey) (*domain.CampaignEvent, error)
	EndCampaign(ctx context.Context, campaign common.Address, key *ecdsa.PrivateKey) error
	MintImpactNFT(ctx context.Context, nft, donor, matchingDonor common.Address, key *ecdsa.PrivateKey, impactAmount *big.Int) (*big.Int, common.Hash, error)
}

// RPCCaller executes JSON-RPC requests. Satisfied by *rpc.Client from go-ethereum/rpc.
type RPCCaller interface {
	CallContext(ctx context.Context, result any, method string, args ...any) error
}

var (
	_ RPCCaller = (*rpc.Client)(nil)
	_ Chain     = (*Client)(nil)
)

const (
	receiptPollInterval = 250 * time.Millisecond
	receiptTimeout      = 60 * time.Second
	txGasLimit          = 300_000
)

// Client wraps an RPCCaller with explicit JSON-RPC primitives, per-address nonce
// locking, zero-gas EIP-155 offline signing, and receipt polling.
type Client struct {
	rpc   RPCCaller
	codec domain.ContractCodec

	chainIDMu     sync.Mutex
	cachedChainID *big.Int

	nonceMu sync.Mutex
	locks   map[common.Address]*sync.Mutex
}

// NewClient constructs an Ethereum JSON-RPC Client around caller.
func NewClient(caller RPCCaller, codec domain.ContractCodec) *Client {
	return &Client{
		rpc:   caller,
		codec: codec,
		locks: make(map[common.Address]*sync.Mutex),
	}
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

// FilterLogs queries eth_getLogs for the specified contract addresses, inclusive
// block range [fromBlock, toBlock], and topic positions.
func (c *Client) FilterLogs(
	ctx context.Context,
	addresses []common.Address,
	fromBlock, toBlock uint64,
	topics [][]common.Hash,
) ([]types.Log, error) {
	filter := map[string]any{
		"fromBlock": hexutil.EncodeUint64(fromBlock),
		"toBlock":   hexutil.EncodeUint64(toBlock),
	}
	if len(addresses) > 0 {
		filter["address"] = addresses
	}
	if len(topics) > 0 {
		filter["topics"] = topics
	}

	var logs []types.Log
	if err := c.rpc.CallContext(ctx, &logs, "eth_getLogs", filter); err != nil {
		return nil, fmt.Errorf("eth_getLogs: %w", err)
	}
	return logs, nil
}

// SettleMatchingDonation submits Campaign.settleMatchingDonation(matchingDonor)
// and returns the MatchingDonationSettled event parsed from the transaction
// receipt so callers avoid waiting for the next log-scan tick.
func (c *Client) SettleMatchingDonation(ctx context.Context, campaign, matchingDonor common.Address, key *ecdsa.PrivateKey) (*domain.CampaignEvent, error) {
	data, err := c.codec.PackSettleMatchingDonation(matchingDonor)
	if err != nil {
		return nil, fmt.Errorf("pack settleMatchingDonation: %w", err)
	}
	receipt, txHash, err := c.sendAndWait(ctx, campaign, key, data)
	if err != nil {
		return nil, err
	}
	for _, log := range receipt.Logs {
		ev, err := c.codec.ParseCampaignLog(log)
		if err != nil {
			continue
		}
		if ev.Type == domain.CampaignEventMatchingSettled && ev.MatchingDonor == matchingDonor {
			return ev, nil
		}
	}
	return nil, fmt.Errorf("%w: MatchingDonationSettled log not found in tx %s", domain.ErrNotFound, txHash.Hex())
}

// EndCampaign submits Campaign.endCampaign().
func (c *Client) EndCampaign(ctx context.Context, campaign common.Address, key *ecdsa.PrivateKey) error {
	data, err := c.codec.PackEndCampaign()
	if err != nil {
		return fmt.Errorf("pack endCampaign: %w", err)
	}
	_, _, err = c.sendAndWait(ctx, campaign, key, data)
	return err
}

// MintImpactNFT submits CampaignImpactNFT.mint(donor, matchingDonor, impactAmount),
// waits for the receipt, and parses the ImpactMinted log to extract the token ID.
func (c *Client) MintImpactNFT(ctx context.Context, nft, donor, matchingDonor common.Address, key *ecdsa.PrivateKey, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	data, err := c.codec.PackMintImpactNFT(donor, matchingDonor, impactAmount)
	if err != nil {
		return nil, common.Hash{}, fmt.Errorf("pack mintImpactNFT: %w", err)
	}
	receipt, txHash, err := c.sendAndWait(ctx, nft, key, data)
	if err != nil {
		return nil, txHash, err
	}
	for _, log := range receipt.Logs {
		ev, err := c.codec.ParseImpactMinted(log)
		if err != nil {
			continue
		}
		if ev.Donor == donor && ev.MatchingDonor == matchingDonor && ev.ImpactAmount.Cmp(impactAmount) == 0 {
			return ev.TokenID, txHash, nil
		}
	}
	return nil, txHash, fmt.Errorf("%w: ImpactMinted log not found for tx %s", domain.ErrNotFound, txHash.Hex())
}

func (c *Client) chainID(ctx context.Context) (*big.Int, error) {
	c.chainIDMu.Lock()
	cached := c.cachedChainID
	c.chainIDMu.Unlock()
	if cached != nil {
		return cached, nil
	}

	var raw hexutil.Big
	if err := c.rpc.CallContext(ctx, &raw, "eth_chainId"); err != nil {
		return nil, fmt.Errorf("eth_chainId: %w", err)
	}
	id := raw.ToInt()

	c.chainIDMu.Lock()
	c.cachedChainID = id
	c.chainIDMu.Unlock()
	return id, nil
}

func (c *Client) ensureContractDeployed(ctx context.Context, addr common.Address) error {
	var code hexutil.Bytes
	if err := c.rpc.CallContext(ctx, &code, "eth_getCode", addr, "latest"); err != nil {
		return fmt.Errorf("eth_getCode(%s): %w", addr.Hex(), err)
	}
	if len(code) == 0 {
		return fmt.Errorf("%w: %s", domain.ErrContractNotFound, addr.Hex())
	}
	return nil
}

func (c *Client) lockForAddress(addr common.Address) *sync.Mutex {
	c.nonceMu.Lock()
	defer c.nonceMu.Unlock()
	mu, ok := c.locks[addr]
	if !ok {
		mu = &sync.Mutex{}
		c.locks[addr] = mu
	}
	return mu
}

// sendAndWait verifies contract bytecode exists, broadcasts the signed zero-gas
// transaction under the per-address nonce lock, and polls for its receipt after
// the nonce lock is released.
func (c *Client) sendAndWait(ctx context.Context, contract common.Address, key *ecdsa.PrivateKey, data []byte) (*rpcReceipt, common.Hash, error) {
	if err := c.ensureContractDeployed(ctx, contract); err != nil {
		return nil, common.Hash{}, err
	}
	txHash, err := c.broadcastTx(ctx, key, contract, data)
	if err != nil {
		return nil, common.Hash{}, err
	}
	receipt, err := c.waitReceipt(ctx, txHash)
	if err != nil {
		return nil, txHash, err
	}
	return receipt, txHash, nil
}

func (c *Client) broadcastTx(ctx context.Context, key *ecdsa.PrivateKey, to common.Address, data []byte) (common.Hash, error) {
	chainID, err := c.chainID(ctx)
	if err != nil {
		return common.Hash{}, err
	}

	from := crypto.PubkeyToAddress(key.PublicKey)
	mu := c.lockForAddress(from)
	mu.Lock()
	defer mu.Unlock()

	var nonce hexutil.Uint64
	if err := c.rpc.CallContext(ctx, &nonce, "eth_getTransactionCount", from, "pending"); err != nil {
		return common.Hash{}, fmt.Errorf("eth_getTransactionCount(%s, pending): %w", from.Hex(), err)
	}

	signed, err := types.SignNewTx(key, types.NewEIP155Signer(chainID), &types.LegacyTx{
		Nonce:    uint64(nonce),
		GasPrice: new(big.Int),
		Gas:      txGasLimit,
		To:       &to,
		Value:    new(big.Int),
		Data:     data,
	})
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
	return txHash, nil
}

type rpcReceipt struct {
	BlockNumber *hexutil.Uint64 `json:"blockNumber"`
	Status      *hexutil.Uint64 `json:"status"`
	Logs        []types.Log     `json:"logs"`
}

func (c *Client) waitReceipt(ctx context.Context, txHash common.Hash) (*rpcReceipt, error) {
	waitCtx, cancel := context.WithTimeout(ctx, receiptTimeout)
	defer cancel()

	ticker := time.NewTicker(receiptPollInterval)
	defer ticker.Stop()

	for {
		var raw *rpcReceipt
		if err := c.rpc.CallContext(waitCtx, &raw, "eth_getTransactionReceipt", txHash); err == nil && raw != nil && raw.BlockNumber != nil {
			if raw.Status != nil && uint64(*raw.Status) == types.ReceiptStatusFailed {
				return nil, fmt.Errorf("%w: transaction %s reverted", domain.ErrExecutionReverted, txHash.Hex())
			}
			return raw, nil
		}

		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("wait for receipt %s: %w", txHash.Hex(), waitCtx.Err())
		case <-ticker.C:
		}
	}
}
