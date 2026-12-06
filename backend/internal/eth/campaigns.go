package eth

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
)

// ErrContractNotFound indicates that no contract bytecode exists at the target address.
var ErrContractNotFound = errors.New("contract not found at address")

// DeployCampaignRequest specifies parameters for deploying a MatchingDonationCampaign contract.
type DeployCampaignRequest struct {
	From            common.Address
	Destination     common.Address
	DurationSeconds uint64
}

// DeployCampaignResult contains details of a newly deployed MatchingDonationCampaign contract.
type DeployCampaignResult struct {
	ContractAddress common.Address
	TransactionHash common.Hash
	Creator         common.Address
	Destination     common.Address
	DurationSeconds uint64
	BlockNumber     uint64
	GasUsed         uint64
}

// DonateCampaignRequest specifies parameters for donating ETH to a campaign contract.
type DonateCampaignRequest struct {
	From     common.Address
	Campaign common.Address
	Value    *big.Int
}

// DonateCampaignResult contains details of a mined campaign donation transaction.
type DonateCampaignResult struct {
	TransactionHash common.Hash
	Campaign        common.Address
	From            common.Address
	Value           *big.Int
	BlockNumber     uint64
	GasUsed         uint64
}

// EndCampaignRequest specifies parameters for finalizing an elapsed campaign contract.
type EndCampaignRequest struct {
	From     common.Address
	Campaign common.Address
}

// EndCampaignResult contains details of a mined endCampaign transaction.
type EndCampaignResult struct {
	TransactionHash   common.Hash
	Campaign          common.Address
	From              common.Address
	Destination       common.Address
	AmountTransferred *big.Int
	BlockNumber       uint64
	GasUsed           uint64
}

// CampaignStatus represents the on-chain state of a MatchingDonationCampaign contract.
type CampaignStatus struct {
	ContractAddress common.Address
	Creator         common.Address
	Destination     common.Address
	Deadline        uint64
	Balance         *big.Int
	Ended           bool
}

// DeployCampaign compiles constructor arguments with the embedded MatchingDonationCampaign
// bytecode, broadcasts a contract creation transaction, and returns the deployed metadata.
func (s *Service) DeployCampaign(ctx context.Context, req DeployCampaignRequest) (*DeployCampaignResult, error) {
	// TODO: Should also probably ensure this is a known address on the chain
	if req.Destination == (common.Address{}) {
		return nil, errors.New("destination address must not be zero")
	}
	if req.DurationSeconds == 0 {
		return nil, errors.New("durationSeconds must be positive")
	}

	deployData, err := contracts.PackDeployMatchingDonationCampaign(req.Destination, req.DurationSeconds)
	if err != nil {
		return nil, err
	}

	receipt, err := s.executeTransaction(ctx, txParams{
		from:  req.From,
		to:    nil,
		value: big.NewInt(0),
		data:  deployData,
	})
	if err != nil {
		return nil, err
	}
	if receipt.ContractAddress == nil || *receipt.ContractAddress == (common.Address{}) {
		return nil, fmt.Errorf("deployment receipt (%s) missing contractAddress", receipt.TransactionHash.Hex())
	}

	return &DeployCampaignResult{
		ContractAddress: *receipt.ContractAddress,
		TransactionHash: receipt.TransactionHash,
		Creator:         req.From,
		Destination:     req.Destination,
		DurationSeconds: req.DurationSeconds,
		BlockNumber:     uint64(receipt.BlockNumber),
		GasUsed:         uint64(receipt.GasUsed),
	}, nil
}

// DonateToCampaign sends a plain ETH transfer (empty calldata) to trigger receive() on
// the target campaign contract with req.Value wei.
func (s *Service) DonateToCampaign(ctx context.Context, req DonateCampaignRequest) (*DonateCampaignResult, error) {
	if req.Campaign == (common.Address{}) {
		return nil, errors.New("campaign address must not be zero")
	}
	if req.Value == nil || req.Value.Sign() <= 0 {
		return nil, errors.New("donation value must be positive")
	}

	if err := s.ensureContractCode(ctx, req.Campaign); err != nil {
		return nil, err
	}

	to := req.Campaign
	receipt, err := s.executeTransaction(ctx, txParams{
		from:  req.From,
		to:    &to,
		value: req.Value,
	})
	if err != nil {
		return nil, err
	}

	return &DonateCampaignResult{
		TransactionHash: receipt.TransactionHash,
		Campaign:        req.Campaign,
		From:            req.From,
		Value:           new(big.Int).Set(req.Value),
		BlockNumber:     uint64(receipt.BlockNumber),
		GasUsed:         uint64(receipt.GasUsed),
	}, nil
}

// EndCampaign invokes endCampaign() on the target campaign contract to release its balance
// to the pre-registered destination once the campaign period has elapsed.
func (s *Service) EndCampaign(ctx context.Context, req EndCampaignRequest) (*EndCampaignResult, error) {
	if req.Campaign == (common.Address{}) {
		return nil, errors.New("campaign address must not be zero")
	}

	if err := s.ensureContractCode(ctx, req.Campaign); err != nil {
		return nil, err
	}

	campaignABI := contracts.MatchingDonationCampaignABI()
	callData, err := campaignABI.Pack("endCampaign")
	if err != nil {
		return nil, fmt.Errorf("pack endCampaign call: %w", err)
	}

	to := req.Campaign
	receipt, err := s.executeTransaction(ctx, txParams{
		from:  req.From,
		to:    &to,
		value: big.NewInt(0),
		data:  callData,
	})
	if err != nil {
		return nil, err
	}

	dest, payout := extractCampaignEndedDetails(req.Campaign, receipt.Logs)

	return &EndCampaignResult{
		TransactionHash:   receipt.TransactionHash,
		Campaign:          req.Campaign,
		From:              req.From,
		Destination:       dest,
		AmountTransferred: payout,
		BlockNumber:       uint64(receipt.BlockNumber),
		GasUsed:           uint64(receipt.GasUsed),
	}, nil
}

// GetCampaign reads the on-chain state of a MatchingDonationCampaign contract via eth_call.
func (s *Service) GetCampaign(ctx context.Context, campaign common.Address) (*CampaignStatus, error) {
	if campaign == (common.Address{}) {
		return nil, errors.New("campaign address must not be zero")
	}

	if err := s.ensureContractCode(ctx, campaign); err != nil {
		return nil, err
	}

	campaignABI := contracts.MatchingDonationCampaignABI()
	callData, err := campaignABI.Pack("getStatus")
	if err != nil {
		return nil, fmt.Errorf("pack getStatus call: %w", err)
	}

	var rawOut hexutil.Bytes
	err = s.rpcCall(ctx, &rawOut, "eth_call", callArgs{
		To:   campaign.Hex(),
		Data: hexutil.Encode(callData),
	}, "latest")
	if err != nil {
		return nil, classifyRPCError("eth_call", err)
	}
	if len(rawOut) == 0 {
		return nil, fmt.Errorf("eth_call getStatus (%s): empty response", campaign.Hex())
	}

	values, err := campaignABI.Unpack("getStatus", rawOut)
	if err != nil {
		return nil, fmt.Errorf("unpack getStatus output: %w", err)
	}
	if len(values) != 5 {
		return nil, fmt.Errorf("unexpected getStatus output count: %d", len(values))
	}

	creator, ok1 := values[0].(common.Address)
	destination, ok2 := values[1].(common.Address)
	deadline, ok3 := values[2].(*big.Int)
	balance, ok4 := values[3].(*big.Int)
	ended, ok5 := values[4].(bool)
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		return nil, errors.New("unexpected ABI field types from getStatus")
	}

	return &CampaignStatus{
		ContractAddress: campaign,
		Creator:         creator,
		Destination:     destination,
		Deadline:        deadline.Uint64(),
		Balance:         balance,
		Ended:           ended,
	}, nil
}

func (s *Service) ensureContractCode(ctx context.Context, addr common.Address) error {
	var code hexutil.Bytes
	if err := s.rpcCall(ctx, &code, "eth_getCode", addr.Hex(), "latest"); err != nil {
		return fmt.Errorf("eth_getCode: %w", err)
	}
	// TODO: Should we have additional validation that the provided address is actually a proper
	// campaign contract? Perhaps just an immutable identifying value?
	if len(code) == 0 {
		return fmt.Errorf("%w: %s", ErrContractNotFound, addr.Hex())
	}
	return nil
}

func extractCampaignEndedDetails(contractAddr common.Address, logs []rpcLog) (common.Address, *big.Int) {
	campaignABI := contracts.MatchingDonationCampaignABI()
	ev, ok := campaignABI.Events["CampaignEnded"]
	if !ok {
		return common.Address{}, big.NewInt(0)
	}
	for _, lg := range logs {
		if lg.Address != contractAddr || len(lg.Topics) < 3 || lg.Topics[0] != ev.ID {
			continue
		}
		dest := common.BytesToAddress(lg.Topics[2].Bytes())
		vals, err := campaignABI.Unpack("CampaignEnded", lg.Data)
		if err == nil && len(vals) == 1 {
			if amt, ok := vals[0].(*big.Int); ok && amt != nil {
				return dest, new(big.Int).Set(amt)
			}
		}
		return dest, big.NewInt(0)
	}
	return common.Address{}, big.NewInt(0)
}
