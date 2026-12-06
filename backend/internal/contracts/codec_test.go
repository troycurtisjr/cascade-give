package contracts_test

import (
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

func TestCodec_ValidationAndTopics(t *testing.T) {
	var codec domain.ContractCodec = contracts.NewCodec()

	topics := codec.CampaignEventTopics()
	if len(topics) != 4 {
		t.Fatalf("expected 4 campaign event topics, got %d", len(topics))
	}
	seen := make(map[common.Hash]bool, len(topics))
	for _, topic := range topics {
		if topic == (common.Hash{}) {
			t.Fatal("expected non-zero event topic hash")
		}
		if seen[topic] {
			t.Fatalf("duplicate event topic %s", topic.Hex())
		}
		seen[topic] = true
	}

	overflow := new(big.Int).Lsh(big.NewInt(1), 256)
	badInputs := []*big.Int{nil, big.NewInt(-1), overflow}
	for _, bad := range badInputs {
		if _, err := codec.PackDonate(bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackDonate(%v): expected ErrValidation, got %v", bad, err)
		}
		if _, err := codec.PackRegisterMatchingDonor(bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackRegisterMatchingDonor(%v): expected ErrValidation, got %v", bad, err)
		}
		if _, err := codec.PackMintImpactNFT(common.Address{}, common.Address{}, bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackMintImpactNFT(%v): expected ErrValidation, got %v", bad, err)
		}
		if _, err := codec.PackBurnImpactNFT(bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackBurnImpactNFT(%v): expected ErrValidation, got %v", bad, err)
		}
		if _, err := contracts.PackMintCGT(common.Address{}, bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackMintCGT(%v): expected ErrValidation, got %v", bad, err)
		}
		if _, err := contracts.PackApproveERC20(common.Address{}, bad); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("PackApproveERC20(%v): expected ErrValidation, got %v", bad, err)
		}
	}
}

func TestCodec_DecodeRevert_StandardAndEdgeCases(t *testing.T) {
	codec := contracts.NewCodec()

	// Empty revert data
	if err := codec.DecodeRevert(nil); !errors.Is(err, domain.ErrExecutionReverted) {
		t.Fatalf("expected ErrExecutionReverted for nil data, got %v", err)
	}

	// Short malformed revert data
	if err := codec.DecodeRevert([]byte{0xde, 0xad}); !errors.Is(err, domain.ErrExecutionReverted) {
		t.Fatalf("expected ErrExecutionReverted for short data, got %v", err)
	}

	// Unknown 4-byte selector
	err := codec.DecodeRevert([]byte{0xde, 0xad, 0xbe, 0xef})
	if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "0xdeadbeef") {
		t.Fatalf("expected unknown selector error wrapping ErrExecutionReverted, got %v", err)
	}

	// Standard Error(string)
	stringType, err := abi.NewType("string", "", nil)
	if err != nil {
		t.Fatalf("NewType(string): %v", err)
	}
	encodedReason, err := (abi.Arguments{{Type: stringType}}).Pack("insufficient funds")
	if err != nil {
		t.Fatalf("pack Error(string): %v", err)
	}
	revertPayload := append([]byte{0x08, 0xc3, 0x79, 0xa0}, encodedReason...)
	err = codec.DecodeRevert(revertPayload)
	if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "insufficient funds") {
		t.Fatalf("expected Error(string) reason in %v", err)
	}

	// Standard Panic(uint256) (0x11 = arithmetic overflow/underflow)
	uint256Type, err := abi.NewType("uint256", "", nil)
	if err != nil {
		t.Fatalf("NewType(uint256): %v", err)
	}
	encodedPanic, err := (abi.Arguments{{Type: uint256Type}}).Pack(big.NewInt(0x11))
	if err != nil {
		t.Fatalf("pack Panic(uint256): %v", err)
	}
	panicPayload := append([]byte{0x4e, 0x48, 0x7b, 0x71}, encodedPanic...)
	err = codec.DecodeRevert(panicPayload)
	if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "Panic") {
		t.Fatalf("expected Panic description wrapping ErrExecutionReverted, got %v", err)
	}

	// Custom error with arguments: DuplicateImpactNFT(donor, matchingDonor)
	donor := common.HexToAddress("0x1111111111111111111111111111111111111111")
	matcher := common.HexToAddress("0x2222222222222222222222222222222222222222")
	dupErr, ok := contracts.CampaignImpactNFTABI().Errors["DuplicateImpactNFT"]
	if !ok {
		t.Fatal("missing DuplicateImpactNFT error in ABI")
	}
	dupPayload, err := dupErr.Inputs.Pack(donor, matcher)
	if err != nil {
		t.Fatalf("pack DuplicateImpactNFT args: %v", err)
	}
	fullDup := append(dupErr.ID.Bytes()[:4], dupPayload...)
	err = codec.DecodeRevert(fullDup)
	if !errors.Is(err, domain.ErrExecutionReverted) {
		t.Fatalf("expected ErrExecutionReverted, got %v", err)
	}
	if !strings.Contains(err.Error(), "DuplicateImpactNFT("+donor.Hex()+", "+matcher.Hex()+")") {
		t.Fatalf("unexpected decoded custom error: %v", err)
	}
}

func TestCodec_LogParsingErrors(t *testing.T) {
	codec := contracts.NewCodec()

	if _, err := codec.ParseCampaignLog(types.Log{}); err == nil {
		t.Fatal("expected error for empty log")
	}
	if _, err := codec.ParseCampaignLog(types.Log{Topics: []common.Hash{common.HexToHash("0x1234")}}); err == nil {
		t.Fatal("expected error for unknown topic")
	}
	if _, err := codec.ParseImpactMinted(types.Log{}); err == nil {
		t.Fatal("expected error for empty ImpactMinted log")
	}
}
