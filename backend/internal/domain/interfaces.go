package domain

import (
	"context"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

// CampaignFilter specifies optional filtering criteria for listing campaigns.
type CampaignFilter struct {
	OrgID  string
	Status CampaignStatus
	Query  string
}

// CampaignEventType identifies a decoded on-chain event emitted by a Campaign contract.
type CampaignEventType string

const (
	CampaignEventDonation         CampaignEventType = "Donation"
	CampaignEventNewMatchingDonor CampaignEventType = "NewMatchingDonor"
	CampaignEventEnded            CampaignEventType = "CampaignEnded"
	CampaignEventMatchingSettled  CampaignEventType = "MatchingDonationSettled"
)

// CampaignEvent holds the decoded payload and chain metadata of a Campaign contract log.
type CampaignEvent struct {
	Type          CampaignEventType
	BlockNumber   uint64
	TxHash        common.Hash
	LogIndex      uint
	Donor         common.Address // Set for Donation and NewMatchingDonor
	Amount        *big.Int       // Set for Donation and NewMatchingDonor
	MatchingDonor common.Address // Set for MatchingDonationSettled
	Matched       *big.Int       // Set for MatchingDonationSettled
	Refunded      *big.Int       // Set for MatchingDonationSettled
}

// ImpactMintedEvent holds the decoded payload of a CampaignImpactNFT ImpactMinted log.
type ImpactMintedEvent struct {
	TokenID       *big.Int
	Donor         common.Address
	MatchingDonor common.Address
	ImpactAmount  *big.Int
	BlockNumber   uint64
	TxHash        common.Hash
	LogIndex      uint
}

// CreateOrganizationInput contains the caller-supplied profile fields for organization signup.
type CreateOrganizationInput struct {
	Name    string
	Mission string
}

// CreateOrganizationResult contains the persisted Organization and the one-time plaintext API token.
type CreateOrganizationResult struct {
	Organization Organization
	APIToken     string
}

// CreateCampaignInput contains the explicit parameters required to deploy and persist a Campaign.
type CreateCampaignInput struct {
	OrgID              string
	Name               string
	Description        string
	EndTime            time.Time
	BeneficiaryAddress common.Address
	TokenAddress       common.Address
}

// CampaignDonorsResult combines chronological individual donations with per-donor cascading impact rollups.
type CampaignDonorsResult struct {
	Donations []Donation
	Donors    []DonorImpactSummary
}

// Store defines persistence operations implemented by internal/db and consumed by
// internal/monitor and internal/app.
type Store interface {
	// Organizations & bearer token hash lookup
	CreateOrganization(ctx context.Context, org *Organization) error
	GetOrganization(ctx context.Context, id string) (*Organization, error)
	GetOrganizationByTokenHash(ctx context.Context, tokenHash string) (*Organization, error)
	ListOrganizations(ctx context.Context, query string) ([]Organization, error)

	// Campaigns & chain scan cursors
	CreateCampaign(ctx context.Context, campaign *Campaign) error
	GetCampaign(ctx context.Context, id string) (*Campaign, error)
	ListCampaigns(ctx context.Context, filter CampaignFilter) ([]Campaign, error)
	// ListActiveOrScanPendingCampaigns returns campaigns requiring chain monitoring:
	// in-progress campaigns as well as ended campaigns that still have unsettled
	// matching donors or settled commitments awaiting Impact NFT minting.
	ListActiveOrScanPendingCampaigns(ctx context.Context) ([]Campaign, error)
	UpdateCampaignScanCursor(ctx context.Context, campaignID string, lastScannedBlock uint64) error
	MarkCampaignEnded(ctx context.Context, campaignID string) error

	// Idempotent chain event persistence
	RecordDonation(ctx context.Context, donation Donation) error
	RecordNewMatchingDonor(ctx context.Context, matchingDonor MatchingDonor) error
	RecordMatchingSettlement(ctx context.Context, campaignID string, donorAddress common.Address, matchedAmount, refundedAmount *big.Int) error

	// Campaign donations, matching donors, cascading impact rollups & Impact NFTs
	ListDonationsByCampaign(ctx context.Context, campaignID string) ([]Donation, error)
	ListMatchingDonorsByCampaign(ctx context.Context, campaignID string) ([]MatchingDonor, error)
	ListUnsettledMatchingDonors(ctx context.Context, campaignID string) ([]MatchingDonor, error)
	ListDonorImpactSummaries(ctx context.Context, campaignID string) ([]DonorImpactSummary, error)
	RecordImpactNFT(ctx context.Context, nft ImpactNFT) error
	ListImpactNFTsByCampaign(ctx context.Context, campaignID string) ([]ImpactNFT, error)
	MarkImpactNFTBurned(ctx context.Context, campaignID string, tokenID *big.Int) error
}

// ContractCodec defines ABI packing, log decoding, and custom Solidity revert decoding
// implemented by internal/contracts and consumed by internal/monitor and internal/app.
type ContractCodec interface {
	// Campaign deploy & call packing
	PackDeployCampaign(token common.Address, endTime uint64, beneficiary common.Address) ([]byte, error)
	PackRegisterMatchingDonor(amount *big.Int) ([]byte, error)
	PackDonate(amount *big.Int) ([]byte, error)
	PackEndCampaign() ([]byte, error)
	PackSettleMatchingDonation(matchingDonor common.Address) ([]byte, error)
	PackImpactNFT() ([]byte, error)
	UnpackImpactNFT(output []byte) (common.Address, error)

	// CampaignImpactNFT call packing
	PackMintImpactNFT(donor, matchingDonor common.Address, impactAmount *big.Int) ([]byte, error)
	PackBurnImpactNFT(tokenID *big.Int) ([]byte, error)

	// Event topic filtering & log unpacking
	CampaignEventTopics() []common.Hash
	ParseCampaignLog(log types.Log) (*CampaignEvent, error)
	ParseImpactMinted(log types.Log) (*ImpactMintedEvent, error)

	// Custom Solidity error / revert decoding (wraps ErrExecutionReverted)
	DecodeRevert(data []byte) error
}

// Service defines all HTTP-facing application operations implemented by internal/app
// and consumed by internal/server.
type Service interface {
	// Organization auth & management
	CreateOrganization(ctx context.Context, input CreateOrganizationInput) (*CreateOrganizationResult, error)
	AuthenticateOrganization(ctx context.Context, bearerToken string) (*Organization, error)
	GetOrganization(ctx context.Context, orgID string) (*Organization, error)
	ListOrganizations(ctx context.Context, query string) ([]Organization, error)
	CreateCampaign(ctx context.Context, input CreateCampaignInput) (*Campaign, error)
	BurnImpactNFT(ctx context.Context, orgID, campaignID string, tokenID *big.Int) (*ImpactNFT, error)

	// Public discovery
	GetCampaign(ctx context.Context, campaignID string) (*Campaign, error)
	ListCampaigns(ctx context.Context, filter CampaignFilter) ([]Campaign, error)
	ListCampaignMatchingDonors(ctx context.Context, campaignID string) ([]MatchingDonor, error)
	GetCampaignDonors(ctx context.Context, campaignID string) (*CampaignDonorsResult, error)
	ListCampaignImpactNFTs(ctx context.Context, campaignID string) ([]ImpactNFT, error)

	// Unsigned transaction sequence builders
	BuildMatchingTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]UnsignedTx, error)
	BuildDonateTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]UnsignedTx, error)
}
