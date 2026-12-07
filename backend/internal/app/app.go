// Package app implements domain.Service, wiring together the contracts codec,
// eth engine, db store, and chain monitor into a cohesive application service.
package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
)

// tokenBytes is the number of random bytes used to generate a bearer API token.
const tokenBytes = 32

// Service implements domain.Service by bridging contracts, eth, db, and monitor.
type Service struct {
	store  domain.Store
	codec  domain.ContractCodec
	eth    *eth.Client
	chain  monitor.Chain
}

// New constructs a Service backed by store, codec, and an RPC caller. The same
// RPC caller is shared between the eth.Client (service operations such as
// deploying campaigns and building unsigned txs) and the monitor.Client
// (monitor chain operations such as settlement and Impact NFT minting).
func New(store domain.Store, codec domain.ContractCodec, rpc eth.RPCCaller) *Service {
	ethClient := eth.NewClient(rpc, eth.WithRevertDecoder(codec.DecodeRevert))
	chainClient := monitor.NewClient(rpc, codec)
	return &Service{
		store: store,
		codec: codec,
		eth:   ethClient,
		chain: chainClient,
	}
}

// Close releases the underlying RPC connection.
func (s *Service) Close() error {
	s.eth.Close()
	return nil
}

// Chain returns the monitor.Chain implementation backed by this service's RPC
// client, suitable for passing to monitor.NewMonitor.
func (s *Service) Chain() monitor.Chain {
	return s.chain
}

// CreateOrganization registers a new fundraising organization: it generates an
// Ethereum keypair for chain operations, generates a cryptographically random
// bearer token, stores the SHA-256 token hash and keypair, and returns the
// plaintext token exactly once.
func (s *Service) CreateOrganization(ctx context.Context, input domain.CreateOrganizationInput) (*domain.CreateOrganizationResult, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, fmt.Errorf("%w: name is required", domain.ErrValidation)
	}
	if strings.TrimSpace(input.Mission) == "" {
		return nil, fmt.Errorf("%w: mission is required", domain.ErrValidation)
	}

	walletAddress, privateKeyHex, err := eth.GenerateAccount()
	if err != nil {
		return nil, fmt.Errorf("generate account: %w", err)
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate api token: %w", err)
	}
	apiToken := hex.EncodeToString(raw)

	// Hash the hex-encoded token string, which is the value returned to the
	// caller and presented as the bearer token in subsequent requests.
	tokenHash := sha256.Sum256([]byte(apiToken))
	apiTokenHash := hex.EncodeToString(tokenHash[:])

	org := &domain.Organization{
		Name:           input.Name,
		Mission:        input.Mission,
		WalletAddress:  walletAddress,
		PrivateKeyHex:  privateKeyHex,
		APITokenHash:   apiTokenHash,
	}

	if err := s.store.CreateOrganization(ctx, org); err != nil {
		return nil, fmt.Errorf("create organization: %w", err)
	}

	return &domain.CreateOrganizationResult{
		Organization: *org,
		APIToken:     apiToken,
	}, nil
}

// AuthenticateOrganization hashes the bearer token with SHA-256 and resolves
// the owning organization via the store.
func (s *Service) AuthenticateOrganization(ctx context.Context, bearerToken string) (*domain.Organization, error) {
	tokenHash := sha256.Sum256([]byte(bearerToken))
	tokenHashHex := hex.EncodeToString(tokenHash[:])
	org, err := s.store.GetOrganizationByTokenHash(ctx, tokenHashHex)
	if err != nil {
		return nil, err
	}
	return org, nil
}

func (s *Service) GetOrganization(ctx context.Context, orgID string) (*domain.Organization, error) {
	return s.store.GetOrganization(ctx, orgID)
}

func (s *Service) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) {
	return s.store.ListOrganizations(ctx, query)
}

// CreateCampaign deploys a Campaign contract on-chain signed by the
// organization's key, reads the deployed impact NFT address, and persists the
// campaign with its seed block and scan cursor.
func (s *Service) CreateCampaign(ctx context.Context, input domain.CreateCampaignInput) (*domain.Campaign, error) {
	if input.EndTime.IsZero() || !input.EndTime.After(time.Now()) {
		return nil, fmt.Errorf("%w: end_time must be in the future", domain.ErrCampaignEnded)
	}

	org, err := s.store.GetOrganization(ctx, input.OrgID)
	if err != nil {
		return nil, err
	}

	if err := s.eth.EnsureContractDeployed(ctx, input.TokenAddress); err != nil {
		return nil, fmt.Errorf("token contract: %w", err)
	}

	initCode, err := s.codec.PackDeployCampaign(input.TokenAddress, uint64(input.EndTime.Unix()), input.BeneficiaryAddress)
	if err != nil {
		return nil, fmt.Errorf("pack campaign constructor: %w", err)
	}

	receipt, err := s.eth.DeployContract(ctx, org.PrivateKeyHex, initCode)
	if err != nil {
		return nil, fmt.Errorf("deploy campaign: %w", err)
	}

	var seedBlock uint64
	if receipt.BlockNumber != nil {
		seedBlock = receipt.BlockNumber.Uint64()
	}
	var lastScannedBlock uint64
	if seedBlock > 0 {
		lastScannedBlock = seedBlock - 1
	}

	impactNFTData, err := s.codec.PackImpactNFT()
	if err != nil {
		return nil, fmt.Errorf("pack impactNFT: %w", err)
	}
	nftOutput, err := s.eth.CallContract(ctx, receipt.ContractAddress, impactNFTData)
	if err != nil {
		return nil, fmt.Errorf("read impactNFT: %w", err)
	}
	nftAddress, err := s.codec.UnpackImpactNFT(nftOutput)
	if err != nil {
		return nil, fmt.Errorf("unpack impactNFT: %w", err)
	}

	campaign := &domain.Campaign{
		OrgID:              input.OrgID,
		Name:               input.Name,
		Description:        input.Description,
		TokenAddress:       input.TokenAddress,
		BeneficiaryAddress: input.BeneficiaryAddress,
		ContractAddress:    receipt.ContractAddress,
		NFTContractAddress: nftAddress,
		EndTime:            input.EndTime,
		Status:             domain.CampaignStatusInProgress,
		SeedBlock:          seedBlock,
		LastScannedBlock:   lastScannedBlock,
	}

	if err := s.store.CreateCampaign(ctx, campaign); err != nil {
		return nil, fmt.Errorf("create campaign: %w", err)
	}
	return campaign, nil
}

// BurnImpactNFT verifies the Impact NFT belongs to the campaign and is not
// already burned, burns it on-chain with the organization's key, and marks it
// burned in the store.
func (s *Service) BurnImpactNFT(ctx context.Context, orgID, campaignID string, tokenID *big.Int) (*domain.ImpactNFT, error) {
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if campaign.OrgID != orgID {
		return nil, domain.ErrForbidden
	}

	nfts, err := s.store.ListImpactNFTsByCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	var target *domain.ImpactNFT
	for i := range nfts {
		if nfts[i].TokenID.Cmp(tokenID) == 0 {
			target = &nfts[i]
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("%w: impact nft %s not found on campaign %s", domain.ErrNotFound, tokenID.String(), campaignID)
	}
	if target.Burned {
		return nil, fmt.Errorf("%w: impact nft %s already burned", domain.ErrConflict, tokenID.String())
	}

	org, err := s.store.GetOrganization(ctx, orgID)
	if err != nil {
		return nil, err
	}

	data, err := s.codec.PackBurnImpactNFT(tokenID)
	if err != nil {
		return nil, fmt.Errorf("pack burn: %w", err)
	}

	receipt, err := s.eth.Transact(ctx, org.PrivateKeyHex, eth.TxRequest{
		To:   &campaign.NFTContractAddress,
		Data: data,
	})
	if err != nil {
		return nil, fmt.Errorf("burn impact nft: %w", err)
	}

	if err := s.store.MarkImpactNFTBurned(ctx, campaignID, tokenID); err != nil {
		return nil, fmt.Errorf("mark impact nft burned: %w", err)
	}

	target.Burned = true
	target.TxHash = receipt.TxHash
	return target, nil
}

func (s *Service) GetCampaign(ctx context.Context, campaignID string) (*domain.Campaign, error) {
	return s.store.GetCampaign(ctx, campaignID)
}

func (s *Service) ListCampaigns(ctx context.Context, filter domain.CampaignFilter) ([]domain.Campaign, error) {
	return s.store.ListCampaigns(ctx, filter)
}

func (s *Service) ListCampaignMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return s.store.ListMatchingDonorsByCampaign(ctx, campaignID)
}

func (s *Service) GetCampaignDonors(ctx context.Context, campaignID string) (*domain.CampaignDonorsResult, error) {
	donations, err := s.store.ListDonationsByCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	donors, err := s.store.ListDonorImpactSummaries(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	return &domain.CampaignDonorsResult{
		Donations: donations,
		Donors:    donors,
	}, nil
}

func (s *Service) ListCampaignImpactNFTs(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	return s.store.ListImpactNFTsByCampaign(ctx, campaignID)
}

// BuildMatchingTx returns the unsigned transaction(s) needed for a matching
// donor to register a commitment on an in-progress campaign. It delegates to
// eth.BuildTokenCallTxs which returns [approve, call] when the caller's ERC-20
// allowance is insufficient, or [call] when sufficient.
func (s *Service) BuildMatchingTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]domain.UnsignedTx, error) {
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if campaign.Status != domain.CampaignStatusInProgress {
		return nil, domain.ErrCampaignEnded
	}
	if time.Now().After(campaign.EndTime) {
		return nil, domain.ErrCampaignEnded
	}

	data, err := s.codec.PackRegisterMatchingDonor(amount)
	if err != nil {
		return nil, err
	}

	return s.eth.BuildTokenCallTxs(ctx, eth.TokenCallTxParams{
		From:             from,
		TokenAddress:     campaign.TokenAddress,
		SpenderAndTarget: campaign.ContractAddress,
		Amount:           amount,
		CallData:         data,
		CallDescription:  "register matching donor",
	})
}

// BuildDonateTx returns the unsigned transaction(s) needed for a donor to
// donate to an in-progress campaign. It delegates to eth.BuildTokenCallTxs
// which returns [approve, call] when the caller's ERC-20 allowance is
// insufficient, or [call] when sufficient.
func (s *Service) BuildDonateTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]domain.UnsignedTx, error) {
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if campaign.Status != domain.CampaignStatusInProgress {
		return nil, domain.ErrCampaignEnded
	}
	if time.Now().After(campaign.EndTime) {
		return nil, domain.ErrCampaignEnded
	}

	data, err := s.codec.PackDonate(amount)
	if err != nil {
		return nil, err
	}

	return s.eth.BuildTokenCallTxs(ctx, eth.TokenCallTxParams{
		From:             from,
		TokenAddress:     campaign.TokenAddress,
		SpenderAndTarget: campaign.ContractAddress,
		Amount:           amount,
		CallData:         data,
		CallDescription:  "donate",
	})
}

// Compile-time interface assertions.
var (
	_ domain.Service = (*Service)(nil)

	// db.PostgresStore and contracts.Codec are concrete types wired at the cmd
	// layer; New accepts the interfaces so the service is testable with mocks.
	_ = db.NewPostgresStore
	_ = contracts.NewCodec
)
