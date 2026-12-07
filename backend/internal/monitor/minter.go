package monitor

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Minter orchestrates Impact NFT minting for a settled Matching Donor commitment.
type Minter struct {
	chain Chain
	store domain.Store
	codec domain.ContractCodec
}

// NewMinter constructs a Minter.
func NewMinter(chain Chain, store domain.Store, codec domain.ContractCodec) *Minter {
	return &Minter{chain: chain, store: store, codec: codec}
}

// MintForSettlement mints one CampaignImpactNFT per attributed donor for the
// settled Matching Donor commitment. Donors that already have a non-burned
// Impact NFT for the (campaign, matchingDonor) pair are skipped, making the
// operation safe to retry after a mid-batch restart or RPC failure.
func (m *Minter) MintForSettlement(ctx context.Context, campaign *domain.Campaign, matchingDonor common.Address, matchedAmount *big.Int) ([]domain.ImpactNFT, error) {
	if matchedAmount == nil || matchedAmount.Sign() <= 0 {
		return nil, nil
	}

	donations, err := m.store.ListDonationsByCampaign(ctx, campaign.ID)
	if err != nil {
		return nil, fmt.Errorf("list donations for campaign %s: %w", campaign.ID, err)
	}
	// Donations are walked in chronological order by the attribution calculator;
	// sort defensively here so the source order cannot affect results.
	sortDonations(donations)

	existing, err := m.store.ListImpactNFTsByCampaign(ctx, campaign.ID)
	if err != nil {
		return nil, fmt.Errorf("list impact NFTs for campaign %s: %w", campaign.ID, err)
	}
	minted := nonBurnedByDonor(existing, matchingDonor)

	org, err := m.store.GetOrganization(ctx, campaign.OrgID)
	if err != nil {
		return nil, fmt.Errorf("get organization %s: %w", campaign.OrgID, err)
	}
	key, err := cryptoKey(org.PrivateKeyHex)
	if err != nil {
		return nil, fmt.Errorf("decode organization private key: %w", err)
	}

	attributions := ComputeCascadeAttributions(donations, matchedAmount)

	var mintedNFTs []domain.ImpactNFT
	for _, attr := range attributions {
		if _, ok := minted[attr.Donor]; ok {
			// Already recorded (and not burned) for this matching donor; skip to
			// avoid duplicate minting. Safe to retry after restart.
			continue
		}
		tokenID, txHash, err := m.chain.MintImpactNFT(ctx,
			campaign.NFTContractAddress,
			attr.Donor, matchingDonor, org.WalletAddress, key, attr.ImpactAmount,
		)
		if err != nil {
			return mintedNFTs, fmt.Errorf("mint impact NFT for donor %s matching donor %s campaign %s: %w",
				attr.Donor.Hex(), matchingDonor.Hex(), campaign.ID, err)
		}
		nft := domain.ImpactNFT{
			CampaignID:           campaign.ID,
			TokenID:              tokenID,
			DonorAddress:         attr.Donor,
			MatchingDonorAddress: matchingDonor,
			ImpactAmount:         attr.ImpactAmount,
			TxHash:               txHash,
			Burned:               false,
		}
		if err := m.store.RecordImpactNFT(ctx, nft); err != nil {
			return mintedNFTs, fmt.Errorf("record impact NFT: %w", err)
		}
		mintedNFTs = append(mintedNFTs, nft)
		minted[attr.Donor] = struct{}{}
	}
	return mintedNFTs, nil
}

// nonBurnedByDonor returns the set of donor addresses that already have a
// non-burned Impact NFT for the given matching donor.
func nonBurnedByDonor(nfts []domain.ImpactNFT, matchingDonor common.Address) map[common.Address]struct{} {
	out := make(map[common.Address]struct{}, len(nfts))
	for _, nft := range nfts {
		if nft.Burned {
			continue
		}
		if nft.MatchingDonorAddress == matchingDonor {
			out[nft.DonorAddress] = struct{}{}
		}
	}
	return out
}

func sortDonations(donations []domain.Donation) {
	for i := 0; i < len(donations); i++ {
		for j := i + 1; j < len(donations); j++ {
			if donations[j].BlockNumber < donations[i].BlockNumber ||
				(donations[j].BlockNumber == donations[i].BlockNumber && donations[j].LogIndex < donations[i].LogIndex) {
				donations[i], donations[j] = donations[j], donations[i]
			}
		}
	}
}
