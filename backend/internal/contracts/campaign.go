package contracts

import (
	_ "embed"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

//go:generate solc-static --evm-version prague --base-path ../../../contracts --overwrite --abi --bin -o artifacts @openzeppelin/contracts/=lib/openzeppelin-contracts/contracts/ ../../../contracts/MatchingDonationCampaign.sol

//go:embed artifacts/MatchingDonationCampaign.abi
var rawCampaignABI string

//go:embed artifacts/MatchingDonationCampaign.bin
var rawCampaignBin string

var (
	campaignABI      abi.ABI
	campaignBytecode []byte
)

func init() {
	parsed, err := abi.JSON(strings.NewReader(rawCampaignABI))
	if err != nil {
		panic(fmt.Sprintf("parse embedded MatchingDonationCampaign ABI: %v", err))
	}
	campaignABI = parsed

	hexStr := strings.TrimSpace(rawCampaignBin)
	hexStr = strings.TrimPrefix(hexStr, "0x")
	code, err := hex.DecodeString(hexStr)
	if err != nil || len(code) == 0 {
		panic(fmt.Sprintf("decode embedded MatchingDonationCampaign bytecode: %v", err))
	}
	campaignBytecode = code
}

// MatchingDonationCampaignABI returns a copy of the parsed ABI for MatchingDonationCampaign.
func MatchingDonationCampaignABI() abi.ABI {
	return campaignABI
}

// MatchingDonationCampaignBytecode returns a copy of the compiled creation bytecode.
func MatchingDonationCampaignBytecode() []byte {
	out := make([]byte, len(campaignBytecode))
	copy(out, campaignBytecode)
	return out
}

// PackDeployMatchingDonationCampaign encodes the creation bytecode concatenated with
// ABI-encoded constructor arguments (_destination, _durationSeconds).
func PackDeployMatchingDonationCampaign(destination common.Address, durationSeconds uint64) ([]byte, error) {
	ctorArgs, err := campaignABI.Pack("", destination, new(big.Int).SetUint64(durationSeconds))
	if err != nil {
		return nil, fmt.Errorf("pack constructor arguments: %w", err)
	}
	payload := make([]byte, len(campaignBytecode)+len(ctorArgs))
	copy(payload, campaignBytecode)
	copy(payload[len(campaignBytecode):], ctorArgs)
	return payload, nil
}

// FormatRevertData attempts to decode standard Error(string) or MatchingDonationCampaign
// custom errors from raw revert data bytes. Returns "" if data cannot be decoded.
func FormatRevertData(data []byte) string {
	if len(data) < 4 {
		return ""
	}
	if reason, err := abi.UnpackRevert(data); err == nil && reason != "" {
		return reason
	}
	var id [4]byte
	copy(id[:], data[:4])
	abiErr, err := campaignABI.ErrorByID(id)
	if err != nil {
		return ""
	}
	unpacked, err := abiErr.Unpack(data)
	if err != nil {
		return abiErr.Name
	}
	args, ok := unpacked.([]any)
	if !ok || len(args) == 0 {
		return abiErr.Name
	}
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = fmt.Sprint(arg)
	}
	return fmt.Sprintf("%s(%s)", abiErr.Name, strings.Join(parts, ", "))
}
