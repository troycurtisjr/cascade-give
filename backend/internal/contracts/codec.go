package contracts

import (
	_ "embed"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

//go:generate solc-static --evm-version prague --base-path ../../../contracts --overwrite --abi --bin -o artifacts @openzeppelin/contracts/=lib/openzeppelin-contracts/contracts/ ../../../contracts/CascadeGiveToken.sol ../../../contracts/CampaignImpactNFT.sol ../../../contracts/Campaign.sol

//go:embed artifacts/CascadeGiveToken.abi
var rawCGTABI string

//go:embed artifacts/CascadeGiveToken.bin
var rawCGTBin string

//go:embed artifacts/CampaignImpactNFT.abi
var rawImpactNFTABI string

//go:embed artifacts/CampaignImpactNFT.bin
var rawImpactNFTBin string

//go:embed artifacts/Campaign.abi
var rawCampaignABI string

//go:embed artifacts/Campaign.bin
var rawCampaignBin string

//go:embed artifacts/SafeERC20.abi
var rawSafeERC20ABI string

var (
	cgtABI           abi.ABI
	cgtBytecode      []byte
	impactNFTABI     abi.ABI
	impactNFTBin     []byte
	campaignABI      abi.ABI
	campaignBytecode []byte
	safeERC20ABI     abi.ABI

	revertABIs []abi.ABI

	topicDonation         common.Hash
	topicNewMatchingDonor common.Hash
	topicCampaignEnded    common.Hash
	topicMatchingSettled  common.Hash
	topicImpactMinted     common.Hash
)

var maxUint256 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

func init() {
	cgtABI = mustParseABI("CascadeGiveToken", rawCGTABI)
	cgtBytecode = mustDecodeBin("CascadeGiveToken", rawCGTBin)

	impactNFTABI = mustParseABI("CampaignImpactNFT", rawImpactNFTABI)
	impactNFTBin = mustDecodeBin("CampaignImpactNFT", rawImpactNFTBin)

	campaignABI = mustParseABI("Campaign", rawCampaignABI)
	campaignBytecode = mustDecodeBin("Campaign", rawCampaignBin)

	safeERC20ABI = mustParseABI("SafeERC20", rawSafeERC20ABI)

	revertABIs = []abi.ABI{
		campaignABI,
		impactNFTABI,
		cgtABI,
		safeERC20ABI,
	}

	topicDonation = mustEventID(campaignABI, "Donation")
	topicNewMatchingDonor = mustEventID(campaignABI, "NewMatchingDonor")
	topicCampaignEnded = mustEventID(campaignABI, "CampaignEnded")
	topicMatchingSettled = mustEventID(campaignABI, "MatchingDonationSettled")
	topicImpactMinted = mustEventID(impactNFTABI, "ImpactMinted")
}

func mustParseABI(name, raw string) abi.ABI {
	parsed, err := abi.JSON(strings.NewReader(raw))
	if err != nil {
		panic(fmt.Sprintf("parse embedded %s ABI: %v", name, err))
	}
	return parsed
}

func mustDecodeBin(name, raw string) []byte {
	hexStr := strings.TrimSpace(raw)
	hexStr = strings.TrimPrefix(hexStr, "0x")
	code, err := hex.DecodeString(hexStr)
	if err != nil || len(code) == 0 {
		panic(fmt.Sprintf("decode embedded %s bytecode: %v", name, err))
	}
	return code
}

func mustEventID(contractABI abi.ABI, eventName string) common.Hash {
	ev, ok := contractABI.Events[eventName]
	if !ok {
		panic(fmt.Sprintf("missing ABI event %q", eventName))
	}
	return ev.ID
}

func cloneBytes(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func validateUint256(name string, v *big.Int) error {
	if v == nil {
		return fmt.Errorf("%w: %s must not be nil", domain.ErrValidation, name)
	}
	if v.Sign() < 0 {
		return fmt.Errorf("%w: %s must not be negative", domain.ErrValidation, name)
	}
	if v.Cmp(maxUint256) > 0 {
		return fmt.Errorf("%w: %s exceeds uint256", domain.ErrValidation, name)
	}
	return nil
}

// ImpactData represents the on-chain ImpactData struct stored per tokenId on CampaignImpactNFT.
type ImpactData struct {
	Donor         common.Address
	MatchingDonor common.Address
	ImpactAmount  *big.Int
}

// Codec implements domain.ContractCodec and provides helper packers/unpackers for
// CascadeGiveToken, CampaignImpactNFT, Campaign, and standard ERC-20 interactions.
type Codec struct{}

var _ domain.ContractCodec = (*Codec)(nil)

var defaultCodec = &Codec{}

// NewCodec returns a new ContractCodec instance backed by the embedded Solidity artifacts.
func NewCodec() *Codec {
	return &Codec{}
}

// CampaignABI returns the parsed ABI of the Campaign contract.
func CampaignABI() abi.ABI {
	return campaignABI
}

// CampaignBytecode returns a copy of the compiled creation bytecode of Campaign.
func CampaignBytecode() []byte {
	return cloneBytes(campaignBytecode)
}

// CampaignImpactNFTABI returns the parsed ABI of the CampaignImpactNFT contract.
func CampaignImpactNFTABI() abi.ABI {
	return impactNFTABI
}

// CampaignImpactNFTBytecode returns a copy of the compiled creation bytecode of CampaignImpactNFT.
func CampaignImpactNFTBytecode() []byte {
	return cloneBytes(impactNFTBin)
}

// CascadeGiveTokenABI returns the parsed ABI of the CascadeGiveToken (CGT) contract.
func CascadeGiveTokenABI() abi.ABI {
	return cgtABI
}

// CascadeGiveTokenBytecode returns a copy of the compiled creation bytecode of CascadeGiveToken.
func CascadeGiveTokenBytecode() []byte {
	return cloneBytes(cgtBytecode)
}

// PackDeployCampaign encodes the Campaign creation bytecode concatenated with ABI-encoded
// constructor arguments (token, endTime, beneficiary).
func (c *Codec) PackDeployCampaign(token common.Address, endTime uint64, beneficiary common.Address) ([]byte, error) {
	ctorArgs, err := campaignABI.Pack("", token, endTime, beneficiary)
	if err != nil {
		return nil, fmt.Errorf("pack Campaign constructor: %w", err)
	}
	payload := make([]byte, len(campaignBytecode)+len(ctorArgs))
	copy(payload, campaignBytecode)
	copy(payload[len(campaignBytecode):], ctorArgs)
	return payload, nil
}

// PackRegisterMatchingDonor encodes Campaign.registerMatchingDonor(amount).
func (c *Codec) PackRegisterMatchingDonor(amount *big.Int) ([]byte, error) {
	if err := validateUint256("amount", amount); err != nil {
		return nil, err
	}
	data, err := campaignABI.Pack("registerMatchingDonor", amount)
	if err != nil {
		return nil, fmt.Errorf("pack registerMatchingDonor: %w", err)
	}
	return data, nil
}

// PackDonate encodes Campaign.donate(amount).
func (c *Codec) PackDonate(amount *big.Int) ([]byte, error) {
	if err := validateUint256("amount", amount); err != nil {
		return nil, err
	}
	data, err := campaignABI.Pack("donate", amount)
	if err != nil {
		return nil, fmt.Errorf("pack donate: %w", err)
	}
	return data, nil
}

// PackEndCampaign encodes Campaign.endCampaign().
func (c *Codec) PackEndCampaign() ([]byte, error) {
	data, err := campaignABI.Pack("endCampaign")
	if err != nil {
		return nil, fmt.Errorf("pack endCampaign: %w", err)
	}
	return data, nil
}

// PackSettleMatchingDonation encodes Campaign.settleMatchingDonation(matchingDonor).
func (c *Codec) PackSettleMatchingDonation(matchingDonor common.Address) ([]byte, error) {
	data, err := campaignABI.Pack("settleMatchingDonation", matchingDonor)
	if err != nil {
		return nil, fmt.Errorf("pack settleMatchingDonation: %w", err)
	}
	return data, nil
}

// PackImpactNFT encodes the Campaign.impactNFT() getter call.
func (c *Codec) PackImpactNFT() ([]byte, error) {
	data, err := campaignABI.Pack("impactNFT")
	if err != nil {
		return nil, fmt.Errorf("pack impactNFT: %w", err)
	}
	return data, nil
}

// UnpackImpactNFT decodes the return data from Campaign.impactNFT().
func (c *Codec) UnpackImpactNFT(output []byte) (common.Address, error) {
	vals, err := campaignABI.Unpack("impactNFT", output)
	if err != nil {
		return common.Address{}, fmt.Errorf("unpack impactNFT: %w", err)
	}
	if len(vals) != 1 {
		return common.Address{}, fmt.Errorf("unpack impactNFT: unexpected return count %d", len(vals))
	}
	addr, ok := vals[0].(common.Address)
	if !ok {
		return common.Address{}, fmt.Errorf("unpack impactNFT: unexpected return type %T", vals[0])
	}
	return addr, nil
}

// PackMintImpactNFT encodes CampaignImpactNFT.mint(donor, matchingDonor, impactAmount).
func (c *Codec) PackMintImpactNFT(donor, matchingDonor common.Address, impactAmount *big.Int) ([]byte, error) {
	if err := validateUint256("impactAmount", impactAmount); err != nil {
		return nil, err
	}
	data, err := impactNFTABI.Pack("mint", donor, matchingDonor, impactAmount)
	if err != nil {
		return nil, fmt.Errorf("pack mint: %w", err)
	}
	return data, nil
}

// PackBurnImpactNFT encodes CampaignImpactNFT.burn(tokenID).
func (c *Codec) PackBurnImpactNFT(tokenID *big.Int) ([]byte, error) {
	if err := validateUint256("tokenID", tokenID); err != nil {
		return nil, err
	}
	data, err := impactNFTABI.Pack("burn", tokenID)
	if err != nil {
		return nil, fmt.Errorf("pack burn: %w", err)
	}
	return data, nil
}

// CampaignEventTopics returns the topic0 hashes of all Campaign events monitored by the service.
func (c *Codec) CampaignEventTopics() []common.Hash {
	return []common.Hash{
		topicDonation,
		topicNewMatchingDonor,
		topicCampaignEnded,
		topicMatchingSettled,
	}
}

// ParseCampaignLog decodes a raw Ethereum log emitted by a Campaign contract.
func (c *Codec) ParseCampaignLog(log types.Log) (*domain.CampaignEvent, error) {
	if len(log.Topics) == 0 {
		return nil, fmt.Errorf("parse Campaign log: missing topics")
	}

	switch log.Topics[0] {
	case topicDonation:
		if len(log.Topics) != 2 {
			return nil, fmt.Errorf("parse Donation log: expected 2 topics, got %d", len(log.Topics))
		}
		vals, err := campaignABI.Unpack("Donation", log.Data)
		if err != nil || len(vals) != 1 {
			return nil, fmt.Errorf("unpack Donation log data: %w", err)
		}
		amount, ok := vals[0].(*big.Int)
		if !ok {
			return nil, fmt.Errorf("unpack Donation log data: unexpected type %T", vals[0])
		}
		return &domain.CampaignEvent{
			Type:        domain.CampaignEventDonation,
			BlockNumber: log.BlockNumber,
			TxHash:      log.TxHash,
			LogIndex:    log.Index,
			Donor:       common.BytesToAddress(log.Topics[1].Bytes()),
			Amount:      new(big.Int).Set(amount),
		}, nil

	case topicNewMatchingDonor:
		if len(log.Topics) != 2 {
			return nil, fmt.Errorf("parse NewMatchingDonor log: expected 2 topics, got %d", len(log.Topics))
		}
		vals, err := campaignABI.Unpack("NewMatchingDonor", log.Data)
		if err != nil || len(vals) != 1 {
			return nil, fmt.Errorf("unpack NewMatchingDonor log data: %w", err)
		}
		amount, ok := vals[0].(*big.Int)
		if !ok {
			return nil, fmt.Errorf("unpack NewMatchingDonor log data: unexpected type %T", vals[0])
		}
		return &domain.CampaignEvent{
			Type:        domain.CampaignEventNewMatchingDonor,
			BlockNumber: log.BlockNumber,
			TxHash:      log.TxHash,
			LogIndex:    log.Index,
			Donor:       common.BytesToAddress(log.Topics[1].Bytes()),
			Amount:      new(big.Int).Set(amount),
		}, nil

	case topicCampaignEnded:
		if len(log.Topics) != 1 {
			return nil, fmt.Errorf("parse CampaignEnded log: expected 1 topic, got %d", len(log.Topics))
		}
		if len(log.Data) != 0 {
			return nil, fmt.Errorf("parse CampaignEnded log: expected empty data, got %d bytes", len(log.Data))
		}
		return &domain.CampaignEvent{
			Type:        domain.CampaignEventEnded,
			BlockNumber: log.BlockNumber,
			TxHash:      log.TxHash,
			LogIndex:    log.Index,
		}, nil

	case topicMatchingSettled:
		if len(log.Topics) != 2 {
			return nil, fmt.Errorf("parse MatchingDonationSettled log: expected 2 topics, got %d", len(log.Topics))
		}
		vals, err := campaignABI.Unpack("MatchingDonationSettled", log.Data)
		if err != nil || len(vals) != 2 {
			return nil, fmt.Errorf("unpack MatchingDonationSettled log data: %w", err)
		}
		matched, ok1 := vals[0].(*big.Int)
		refunded, ok2 := vals[1].(*big.Int)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("unpack MatchingDonationSettled log data: unexpected argument types")
		}
		return &domain.CampaignEvent{
			Type:          domain.CampaignEventMatchingSettled,
			BlockNumber:   log.BlockNumber,
			TxHash:        log.TxHash,
			LogIndex:      log.Index,
			MatchingDonor: common.BytesToAddress(log.Topics[1].Bytes()),
			Matched:       new(big.Int).Set(matched),
			Refunded:      new(big.Int).Set(refunded),
		}, nil

	default:
		return nil, fmt.Errorf("unknown Campaign event topic %s", log.Topics[0].Hex())
	}
}

// ParseImpactMinted decodes a CampaignImpactNFT ImpactMinted event log.
func (c *Codec) ParseImpactMinted(log types.Log) (*domain.ImpactMintedEvent, error) {
	if len(log.Topics) != 4 {
		return nil, fmt.Errorf("parse ImpactMinted log: expected 4 topics, got %d", len(log.Topics))
	}
	if log.Topics[0] != topicImpactMinted {
		return nil, fmt.Errorf("parse ImpactMinted log: unexpected topic0 %s", log.Topics[0].Hex())
	}

	vals, err := impactNFTABI.Unpack("ImpactMinted", log.Data)
	if err != nil || len(vals) != 1 {
		return nil, fmt.Errorf("unpack ImpactMinted log data: %w", err)
	}
	impactAmount, ok := vals[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("unpack ImpactMinted log data: unexpected type %T", vals[0])
	}

	return &domain.ImpactMintedEvent{
		TokenID:       new(big.Int).SetBytes(log.Topics[1].Bytes()),
		Donor:         common.BytesToAddress(log.Topics[2].Bytes()),
		MatchingDonor: common.BytesToAddress(log.Topics[3].Bytes()),
		ImpactAmount:  new(big.Int).Set(impactAmount),
		BlockNumber:   log.BlockNumber,
		TxHash:        log.TxHash,
		LogIndex:      log.Index,
	}, nil
}

// DecodeRevert decodes standard Error(string), Panic(uint256), and custom Solidity errors
// from raw EVM revert bytes, wrapping domain.ErrExecutionReverted.
func (c *Codec) DecodeRevert(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty revert data", domain.ErrExecutionReverted)
	}
	if len(data) < 4 {
		return fmt.Errorf("%w: malformed revert data 0x%x", domain.ErrExecutionReverted, data)
	}

	// Standard Error(string) (0x08c379a0) and Panic(uint256) (0x4e487b71).
	if reason, err := abi.UnpackRevert(data); err == nil {
		if data[0] == 0x4e && data[1] == 0x48 && data[2] == 0x7b && data[3] == 0x71 {
			return fmt.Errorf("%w: Panic: %s", domain.ErrExecutionReverted, reason)
		}
		if reason == "" {
			return fmt.Errorf("%w: Error(\"\")", domain.ErrExecutionReverted)
		}
		return fmt.Errorf("%w: %s", domain.ErrExecutionReverted, reason)
	}

	var id [4]byte
	copy(id[:], data[:4])

	for _, contractABI := range revertABIs {
		abiErr, err := contractABI.ErrorByID(id)
		if err != nil {
			continue
		}
		unpacked, err := abiErr.Unpack(data)
		if err != nil {
			return fmt.Errorf("%w: %s", domain.ErrExecutionReverted, abiErr.Name)
		}
		args, ok := unpacked.([]any)
		if !ok || len(args) == 0 {
			return fmt.Errorf("%w: %s()", domain.ErrExecutionReverted, abiErr.Name)
		}
		parts := make([]string, len(args))
		for i, arg := range args {
			parts[i] = formatABIArg(arg)
		}
		return fmt.Errorf("%w: %s(%s)", domain.ErrExecutionReverted, abiErr.Name, strings.Join(parts, ", "))
	}

	return fmt.Errorf("%w: unknown error selector 0x%x", domain.ErrExecutionReverted, data[:4])
}

func formatABIArg(arg any) string {
	switch v := arg.(type) {
	case common.Address:
		return v.Hex()
	case *big.Int:
		if v == nil {
			return "0"
		}
		return v.String()
	default:
		return fmt.Sprint(arg)
	}
}

// --- CGT & ERC-20 / Campaign / NFT Helper Packers & Unpackers ---

// PackDeployCGT encodes the creation bytecode for CascadeGiveToken ("Cascade Give Token" / "CGT").
func (c *Codec) PackDeployCGT() ([]byte, error) {
	ctorArgs, err := cgtABI.Pack("")
	if err != nil {
		return nil, fmt.Errorf("pack CascadeGiveToken constructor: %w", err)
	}
	payload := make([]byte, len(cgtBytecode)+len(ctorArgs))
	copy(payload, cgtBytecode)
	copy(payload[len(cgtBytecode):], ctorArgs)
	return payload, nil
}

// PackMintCGT encodes CascadeGiveToken.mint(to, amount).
func (c *Codec) PackMintCGT(to common.Address, amount *big.Int) ([]byte, error) {
	if err := validateUint256("amount", amount); err != nil {
		return nil, err
	}
	data, err := cgtABI.Pack("mint", to, amount)
	if err != nil {
		return nil, fmt.Errorf("pack mint: %w", err)
	}
	return data, nil
}

// PackApproveERC20 encodes IERC20.approve(spender, amount).
func (c *Codec) PackApproveERC20(spender common.Address, amount *big.Int) ([]byte, error) {
	if err := validateUint256("amount", amount); err != nil {
		return nil, err
	}
	data, err := cgtABI.Pack("approve", spender, amount)
	if err != nil {
		return nil, fmt.Errorf("pack approve: %w", err)
	}
	return data, nil
}

// PackTransferERC20 encodes IERC20.transfer(to, amount).
func (c *Codec) PackTransferERC20(to common.Address, amount *big.Int) ([]byte, error) {
	if err := validateUint256("amount", amount); err != nil {
		return nil, err
	}
	data, err := cgtABI.Pack("transfer", to, amount)
	if err != nil {
		return nil, fmt.Errorf("pack transfer: %w", err)
	}
	return data, nil
}

// PackAllowanceERC20 encodes IERC20.allowance(owner, spender).
func (c *Codec) PackAllowanceERC20(owner, spender common.Address) ([]byte, error) {
	data, err := cgtABI.Pack("allowance", owner, spender)
	if err != nil {
		return nil, fmt.Errorf("pack allowance: %w", err)
	}
	return data, nil
}

// UnpackAllowanceERC20 decodes the return data from IERC20.allowance(owner, spender).
func (c *Codec) UnpackAllowanceERC20(output []byte) (*big.Int, error) {
	vals, err := cgtABI.Unpack("allowance", output)
	if err != nil || len(vals) != 1 {
		return nil, fmt.Errorf("unpack allowance: %w", err)
	}
	amount, ok := vals[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("unpack allowance: unexpected type %T", vals[0])
	}
	return new(big.Int).Set(amount), nil
}

// PackBalanceOfERC20 encodes IERC20.balanceOf(account).
func (c *Codec) PackBalanceOfERC20(account common.Address) ([]byte, error) {
	data, err := cgtABI.Pack("balanceOf", account)
	if err != nil {
		return nil, fmt.Errorf("pack balanceOf: %w", err)
	}
	return data, nil
}

// UnpackBalanceOfERC20 decodes the return data from IERC20.balanceOf(account).
func (c *Codec) UnpackBalanceOfERC20(output []byte) (*big.Int, error) {
	vals, err := cgtABI.Unpack("balanceOf", output)
	if err != nil || len(vals) != 1 {
		return nil, fmt.Errorf("unpack balanceOf: %w", err)
	}
	bal, ok := vals[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("unpack balanceOf: unexpected type %T", vals[0])
	}
	return new(big.Int).Set(bal), nil
}

// PackCampaignEnded encodes Campaign.ended().
func (c *Codec) PackCampaignEnded() ([]byte, error) {
	data, err := campaignABI.Pack("ended")
	if err != nil {
		return nil, fmt.Errorf("pack ended: %w", err)
	}
	return data, nil
}

// UnpackCampaignEnded decodes the return data from Campaign.ended().
func (c *Codec) UnpackCampaignEnded(output []byte) (bool, error) {
	vals, err := campaignABI.Unpack("ended", output)
	if err != nil || len(vals) != 1 {
		return false, fmt.Errorf("unpack ended: %w", err)
	}
	ended, ok := vals[0].(bool)
	if !ok {
		return false, fmt.Errorf("unpack ended: unexpected type %T", vals[0])
	}
	return ended, nil
}

// PackTotalDonated encodes Campaign.totalDonated().
func (c *Codec) PackTotalDonated() ([]byte, error) {
	data, err := campaignABI.Pack("totalDonated")
	if err != nil {
		return nil, fmt.Errorf("pack totalDonated: %w", err)
	}
	return data, nil
}

// UnpackTotalDonated decodes the return data from Campaign.totalDonated().
func (c *Codec) UnpackTotalDonated(output []byte) (*big.Int, error) {
	vals, err := campaignABI.Unpack("totalDonated", output)
	if err != nil || len(vals) != 1 {
		return nil, fmt.Errorf("unpack totalDonated: %w", err)
	}
	total, ok := vals[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("unpack totalDonated: unexpected type %T", vals[0])
	}
	return new(big.Int).Set(total), nil
}

// PackMatchingCommitment encodes Campaign.matchingCommitments(matchingDonor).
func (c *Codec) PackMatchingCommitment(matchingDonor common.Address) ([]byte, error) {
	data, err := campaignABI.Pack("matchingCommitments", matchingDonor)
	if err != nil {
		return nil, fmt.Errorf("pack matchingCommitments: %w", err)
	}
	return data, nil
}

// UnpackMatchingCommitment decodes the return data from Campaign.matchingCommitments(matchingDonor).
func (c *Codec) UnpackMatchingCommitment(output []byte) (*big.Int, error) {
	vals, err := campaignABI.Unpack("matchingCommitments", output)
	if err != nil || len(vals) != 1 {
		return nil, fmt.Errorf("unpack matchingCommitments: %w", err)
	}
	commitment, ok := vals[0].(*big.Int)
	if !ok {
		return nil, fmt.Errorf("unpack matchingCommitments: unexpected type %T", vals[0])
	}
	return new(big.Int).Set(commitment), nil
}

// PackNFTOwner encodes Ownable.owner() on CampaignImpactNFT.
func (c *Codec) PackNFTOwner() ([]byte, error) {
	data, err := impactNFTABI.Pack("owner")
	if err != nil {
		return nil, fmt.Errorf("pack owner: %w", err)
	}
	return data, nil
}

// UnpackNFTOwner decodes the return data from Ownable.owner().
func (c *Codec) UnpackNFTOwner(output []byte) (common.Address, error) {
	vals, err := impactNFTABI.Unpack("owner", output)
	if err != nil || len(vals) != 1 {
		return common.Address{}, fmt.Errorf("unpack owner: %w", err)
	}
	owner, ok := vals[0].(common.Address)
	if !ok {
		return common.Address{}, fmt.Errorf("unpack owner: unexpected type %T", vals[0])
	}
	return owner, nil
}

// PackOwnerOfNFT encodes ERC721.ownerOf(tokenID) on CampaignImpactNFT.
func (c *Codec) PackOwnerOfNFT(tokenID *big.Int) ([]byte, error) {
	if err := validateUint256("tokenID", tokenID); err != nil {
		return nil, err
	}
	data, err := impactNFTABI.Pack("ownerOf", tokenID)
	if err != nil {
		return nil, fmt.Errorf("pack ownerOf: %w", err)
	}
	return data, nil
}

// UnpackOwnerOfNFT decodes the return data from ERC721.ownerOf(tokenID).
func (c *Codec) UnpackOwnerOfNFT(output []byte) (common.Address, error) {
	vals, err := impactNFTABI.Unpack("ownerOf", output)
	if err != nil || len(vals) != 1 {
		return common.Address{}, fmt.Errorf("unpack ownerOf: %w", err)
	}
	owner, ok := vals[0].(common.Address)
	if !ok {
		return common.Address{}, fmt.Errorf("unpack ownerOf: unexpected type %T", vals[0])
	}
	return owner, nil
}

// PackImpactData encodes CampaignImpactNFT.impactData(tokenID).
func (c *Codec) PackImpactData(tokenID *big.Int) ([]byte, error) {
	if err := validateUint256("tokenID", tokenID); err != nil {
		return nil, err
	}
	data, err := impactNFTABI.Pack("impactData", tokenID)
	if err != nil {
		return nil, fmt.Errorf("pack impactData: %w", err)
	}
	return data, nil
}

// UnpackImpactData decodes the return data from CampaignImpactNFT.impactData(tokenID).
func (c *Codec) UnpackImpactData(output []byte) (ImpactData, error) {
	vals, err := impactNFTABI.Unpack("impactData", output)
	if err != nil || len(vals) != 3 {
		return ImpactData{}, fmt.Errorf("unpack impactData: %w", err)
	}
	donor, ok1 := vals[0].(common.Address)
	matchingDonor, ok2 := vals[1].(common.Address)
	impactAmount, ok3 := vals[2].(*big.Int)
	if !ok1 || !ok2 || !ok3 {
		return ImpactData{}, fmt.Errorf("unpack impactData: unexpected return types")
	}
	return ImpactData{
		Donor:         donor,
		MatchingDonor: matchingDonor,
		ImpactAmount:  new(big.Int).Set(impactAmount),
	}, nil
}

// PackHasActiveImpactNFT encodes CampaignImpactNFT.hasActiveImpactNFT(donor, matchingDonor).
func (c *Codec) PackHasActiveImpactNFT(donor, matchingDonor common.Address) ([]byte, error) {
	data, err := impactNFTABI.Pack("hasActiveImpactNFT", donor, matchingDonor)
	if err != nil {
		return nil, fmt.Errorf("pack hasActiveImpactNFT: %w", err)
	}
	return data, nil
}

// UnpackHasActiveImpactNFT decodes the return data from CampaignImpactNFT.hasActiveImpactNFT(donor, matchingDonor).
func (c *Codec) UnpackHasActiveImpactNFT(output []byte) (bool, error) {
	vals, err := impactNFTABI.Unpack("hasActiveImpactNFT", output)
	if err != nil || len(vals) != 1 {
		return false, fmt.Errorf("unpack hasActiveImpactNFT: %w", err)
	}
	active, ok := vals[0].(bool)
	if !ok {
		return false, fmt.Errorf("unpack hasActiveImpactNFT: unexpected type %T", vals[0])
	}
	return active, nil
}

// PackTransferFromNFT encodes ERC721.transferFrom(from, to, tokenID).
func (c *Codec) PackTransferFromNFT(from, to common.Address, tokenID *big.Int) ([]byte, error) {
	if err := validateUint256("tokenID", tokenID); err != nil {
		return nil, err
	}
	data, err := impactNFTABI.Pack("transferFrom", from, to, tokenID)
	if err != nil {
		return nil, fmt.Errorf("pack transferFrom: %w", err)
	}
	return data, nil
}

// Package-level convenience wrappers delegating to defaultCodec.

func PackDeployCampaign(token common.Address, endTime uint64, beneficiary common.Address) ([]byte, error) {
	return defaultCodec.PackDeployCampaign(token, endTime, beneficiary)
}

func PackRegisterMatchingDonor(amount *big.Int) ([]byte, error) {
	return defaultCodec.PackRegisterMatchingDonor(amount)
}

func PackDonate(amount *big.Int) ([]byte, error) {
	return defaultCodec.PackDonate(amount)
}

func PackEndCampaign() ([]byte, error) {
	return defaultCodec.PackEndCampaign()
}

func PackSettleMatchingDonation(matchingDonor common.Address) ([]byte, error) {
	return defaultCodec.PackSettleMatchingDonation(matchingDonor)
}

func PackImpactNFT() ([]byte, error) {
	return defaultCodec.PackImpactNFT()
}

func UnpackImpactNFT(output []byte) (common.Address, error) {
	return defaultCodec.UnpackImpactNFT(output)
}

func PackMintImpactNFT(donor, matchingDonor common.Address, impactAmount *big.Int) ([]byte, error) {
	return defaultCodec.PackMintImpactNFT(donor, matchingDonor, impactAmount)
}

func PackBurnImpactNFT(tokenID *big.Int) ([]byte, error) {
	return defaultCodec.PackBurnImpactNFT(tokenID)
}

func CampaignEventTopics() []common.Hash {
	return defaultCodec.CampaignEventTopics()
}

func ParseCampaignLog(log types.Log) (*domain.CampaignEvent, error) {
	return defaultCodec.ParseCampaignLog(log)
}

func ParseImpactMinted(log types.Log) (*domain.ImpactMintedEvent, error) {
	return defaultCodec.ParseImpactMinted(log)
}

func DecodeRevert(data []byte) error {
	return defaultCodec.DecodeRevert(data)
}

func PackDeployCGT() ([]byte, error) {
	return defaultCodec.PackDeployCGT()
}

func PackMintCGT(to common.Address, amount *big.Int) ([]byte, error) {
	return defaultCodec.PackMintCGT(to, amount)
}

func PackApproveERC20(spender common.Address, amount *big.Int) ([]byte, error) {
	return defaultCodec.PackApproveERC20(spender, amount)
}

func PackTransferERC20(to common.Address, amount *big.Int) ([]byte, error) {
	return defaultCodec.PackTransferERC20(to, amount)
}

func PackAllowanceERC20(owner, spender common.Address) ([]byte, error) {
	return defaultCodec.PackAllowanceERC20(owner, spender)
}

func UnpackAllowanceERC20(output []byte) (*big.Int, error) {
	return defaultCodec.UnpackAllowanceERC20(output)
}

func PackBalanceOfERC20(account common.Address) ([]byte, error) {
	return defaultCodec.PackBalanceOfERC20(account)
}

func UnpackBalanceOfERC20(output []byte) (*big.Int, error) {
	return defaultCodec.UnpackBalanceOfERC20(output)
}

func PackCampaignEnded() ([]byte, error) {
	return defaultCodec.PackCampaignEnded()
}

func UnpackCampaignEnded(output []byte) (bool, error) {
	return defaultCodec.UnpackCampaignEnded(output)
}

func PackTotalDonated() ([]byte, error) {
	return defaultCodec.PackTotalDonated()
}

func UnpackTotalDonated(output []byte) (*big.Int, error) {
	return defaultCodec.UnpackTotalDonated(output)
}

func PackMatchingCommitment(matchingDonor common.Address) ([]byte, error) {
	return defaultCodec.PackMatchingCommitment(matchingDonor)
}

func UnpackMatchingCommitment(output []byte) (*big.Int, error) {
	return defaultCodec.UnpackMatchingCommitment(output)
}

func PackNFTOwner() ([]byte, error) {
	return defaultCodec.PackNFTOwner()
}

func UnpackNFTOwner(output []byte) (common.Address, error) {
	return defaultCodec.UnpackNFTOwner(output)
}

func PackOwnerOfNFT(tokenID *big.Int) ([]byte, error) {
	return defaultCodec.PackOwnerOfNFT(tokenID)
}

func UnpackOwnerOfNFT(output []byte) (common.Address, error) {
	return defaultCodec.UnpackOwnerOfNFT(output)
}

func PackImpactData(tokenID *big.Int) ([]byte, error) {
	return defaultCodec.PackImpactData(tokenID)
}

func UnpackImpactData(output []byte) (ImpactData, error) {
	return defaultCodec.UnpackImpactData(output)
}

func PackHasActiveImpactNFT(donor, matchingDonor common.Address) ([]byte, error) {
	return defaultCodec.PackHasActiveImpactNFT(donor, matchingDonor)
}

func UnpackHasActiveImpactNFT(output []byte) (bool, error) {
	return defaultCodec.UnpackHasActiveImpactNFT(output)
}

func PackTransferFromNFT(from, to common.Address, tokenID *big.Int) ([]byte, error) {
	return defaultCodec.PackTransferFromNFT(from, to, tokenID)
}
