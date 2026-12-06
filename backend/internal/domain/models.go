package domain

import (
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
)

// CampaignStatus represents the lifecycle state of a fundraising campaign.
type CampaignStatus string

const (
	CampaignStatusInProgress CampaignStatus = "in_progress"
	CampaignStatusEnded      CampaignStatus = "ended"
)

// Valid reports whether s is a recognized CampaignStatus value.
func (s CampaignStatus) Valid() bool {
	return s == CampaignStatusInProgress || s == CampaignStatusEnded
}

// MatchingStatus represents the escrow state of a matching donor commitment.
type MatchingStatus string

const (
	MatchingStatusInProgress MatchingStatus = "in_progress"
	MatchingStatusSettled    MatchingStatus = "settled"
)

// Valid reports whether s is a recognized MatchingStatus value.
func (s MatchingStatus) Valid() bool {
	return s == MatchingStatusInProgress || s == MatchingStatusSettled
}

// Organization represents a fundraising organization registered on the platform.
type Organization struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Mission       string         `json:"mission"`
	WalletAddress common.Address `json:"wallet_address"`
	PrivateKeyHex string         `json:"-"`
	APITokenHash  string         `json:"-"`
	CreatedAt     time.Time      `json:"created_at"`
}

// Campaign represents an ERC-20 matching donation campaign and its chain scan cursor.
type Campaign struct {
	ID                 string         `json:"id"`
	OrgID              string         `json:"org_id"`
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	TokenAddress       common.Address `json:"token_address"`
	BeneficiaryAddress common.Address `json:"beneficiary_address"`
	ContractAddress    common.Address `json:"contract_address"`
	NFTContractAddress common.Address `json:"nft_contract_address"`
	EndTime            time.Time      `json:"end_time"`
	Status             CampaignStatus `json:"status"`
	SeedBlock          uint64         `json:"seed_block"`
	LastScannedBlock   uint64         `json:"last_scanned_block"`
	CreatedAt          time.Time      `json:"created_at"`
}

// Donation represents an indexed on-chain Donation event on a Campaign contract.
type Donation struct {
	ID           string
	CampaignID   string
	DonorAddress common.Address
	Amount       *big.Int
	BlockNumber  uint64
	TxHash       common.Hash
	LogIndex     uint
}

// MatchingDonor represents an indexed matching commitment and its settlement outcome.
type MatchingDonor struct {
	ID              string
	CampaignID      string
	DonorAddress    common.Address
	CommittedAmount *big.Int
	Status          MatchingStatus
	MatchedAmount   *big.Int
	RefundedAmount  *big.Int
	BlockNumber     uint64
	TxHash          common.Hash
}

// DonorImpactSummary represents a donor's aggregated contributions and unlocked matching
// funds for a campaign (OverallImpact = TotalDonated + TotalMatchedUnlocked).
type DonorImpactSummary struct {
	DonorAddress         common.Address
	TotalDonated         *big.Int
	TotalMatchedUnlocked *big.Int
	OverallImpact        *big.Int
}

// ImpactNFT represents a CampaignImpactNFT minted to attribute unlocked matching funds
// for a (DonorAddress, MatchingDonorAddress) pair.
type ImpactNFT struct {
	ID                   string
	CampaignID           string
	TokenID              *big.Int
	DonorAddress         common.Address
	MatchingDonorAddress common.Address
	ImpactAmount         *big.Int
	TxHash               common.Hash
	Burned               bool
}

// UnsignedTx represents an unsigned Ethereum transaction returned to callers for
// offline EIP-155 signing and direct JSON-RPC broadcast.
type UnsignedTx struct {
	From        common.Address
	To          common.Address
	Nonce       uint64
	GasLimit    uint64
	GasPrice    *big.Int
	Value       *big.Int
	Data        []byte
	ChainID     *big.Int
	Description string
}
