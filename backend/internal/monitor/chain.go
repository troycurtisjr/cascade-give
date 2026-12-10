// Package monitor implements the background chain monitor: batched per-campaign
// Campaign event ingestion, automated post-endTime settlement, and chronological
// cascade attribution driving CampaignImpactNFT minting.
package monitor

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

// BlockHeader aliases eth.BlockHeader for latest block number and timestamp metadata.
type BlockHeader = eth.BlockHeader

// Chain is the narrow set of chain primitives required by the monitor so it can
// be tested with in-memory mocks without a live Besu node.
type Chain interface {
	LatestBlockHeader(ctx context.Context) (BlockHeader, error)
	FilterLogs(ctx context.Context, addresses []common.Address, fromBlock, toBlock uint64, topics [][]common.Hash) ([]types.Log, error)
	SettleMatchingDonation(ctx context.Context, campaign, matchingDonor common.Address, privateKeyHex string) (*domain.CampaignEvent, error)
	EndCampaign(ctx context.Context, campaign common.Address, privateKeyHex string) error
	MintImpactNFT(ctx context.Context, nft, donor, matchingDonor common.Address, privateKeyHex string, impactAmount *big.Int) (*big.Int, common.Hash, error)
}

// Client implements Chain on top of a shared *eth.Client and domain.ContractCodec.
type Client struct {
	*eth.Client
	codec domain.ContractCodec
}

var _ Chain = (*Client)(nil)

// NewClient constructs a monitor Chain Client backed by ethClient and codec.
func NewClient(ethClient *eth.Client, codec domain.ContractCodec) *Client {
	return &Client{
		Client: ethClient,
		codec:  codec,
	}
}

// SettleMatchingDonation submits Campaign.settleMatchingDonation(matchingDonor).
func (c *Client) SettleMatchingDonation(ctx context.Context, campaign, matchingDonor common.Address, privateKeyHex string) (*domain.CampaignEvent, error) {
	if err := c.EnsureContractDeployed(ctx, campaign); err != nil {
		return nil, err
	}
	data, err := c.codec.PackSettleMatchingDonation(matchingDonor)
	if err != nil {
		return nil, fmt.Errorf("pack settleMatchingDonation: %w", err)
	}
	receipt, err := c.Transact(ctx, privateKeyHex, eth.TxRequest{To: &campaign, Data: data})
	if err != nil {
		return nil, err
	}

	for _, log := range receipt.Logs {
		if log == nil {
			continue
		}
		ev, parseErr := c.codec.ParseCampaignLog(*log)
		if parseErr != nil {
			continue
		}
		if ev.Type == domain.CampaignEventMatchingSettled && ev.MatchingDonor == matchingDonor {
			return ev, nil
		}
	}
	return nil, fmt.Errorf("%w: MatchingDonationSettled log not found for tx %s", domain.ErrNotFound, receipt.TxHash.Hex())
}

// EndCampaign submits Campaign.endCampaign().
func (c *Client) EndCampaign(ctx context.Context, campaign common.Address, privateKeyHex string) error {
	if err := c.EnsureContractDeployed(ctx, campaign); err != nil {
		return err
	}
	data, err := c.codec.PackEndCampaign()
	if err != nil {
		return fmt.Errorf("pack endCampaign: %w", err)
	}
	_, err = c.Transact(ctx, privateKeyHex, eth.TxRequest{To: &campaign, Data: data})
	return err
}

// MintImpactNFT submits CampaignImpactNFT.mint(donor, matchingDonor, impactAmount)
// and parses the ImpactMinted log from the receipt to extract the token ID.
func (c *Client) MintImpactNFT(ctx context.Context, nft, donor, matchingDonor common.Address, privateKeyHex string, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	if err := c.EnsureContractDeployed(ctx, nft); err != nil {
		return nil, common.Hash{}, err
	}
	data, err := c.codec.PackMintImpactNFT(donor, matchingDonor, impactAmount)
	if err != nil {
		return nil, common.Hash{}, fmt.Errorf("pack mintImpactNFT: %w", err)
	}
	receipt, err := c.Transact(ctx, privateKeyHex, eth.TxRequest{To: &nft, Data: data})
	if err != nil {
		var txHash common.Hash
		if receipt != nil {
			txHash = receipt.TxHash
		}
		return nil, txHash, err
	}
	for _, log := range receipt.Logs {
		if log == nil {
			continue
		}
		ev, err := c.codec.ParseImpactMinted(*log)
		if err != nil {
			continue
		}
		if ev.Donor == donor && ev.MatchingDonor == matchingDonor && ev.ImpactAmount.Cmp(impactAmount) == 0 {
			return ev.TokenID, receipt.TxHash, nil
		}
	}
	return nil, receipt.TxHash, fmt.Errorf("%w: ImpactMinted log not found for tx %s", domain.ErrNotFound, receipt.TxHash.Hex())
}
