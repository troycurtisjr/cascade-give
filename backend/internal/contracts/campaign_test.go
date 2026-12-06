package contracts_test

import (
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/tracing"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
)

type evmHarness struct {
	t           *testing.T
	stateDB     *state.StateDB
	chainConfig *params.ChainConfig
	currentTime uint64
}

func newEVMHarness(t *testing.T, initialTime uint64) *evmHarness {
	t.Helper()

	stateDB, err := state.New(types.EmptyRootHash, state.NewDatabaseForTesting())
	if err != nil {
		t.Fatalf("create stateDB: %v", err)
	}

	cfgCopy := *params.AllDevChainProtocolChanges
	zero := uint64(0)
	cfgCopy.ShanghaiTime = &zero
	cfgCopy.CancunTime = &zero
	cfgCopy.PragueTime = &zero

	return &evmHarness{
		t:           t,
		stateDB:     stateDB,
		chainConfig: &cfgCopy,
		currentTime: initialTime,
	}
}

func (h *evmHarness) fund(addr common.Address, wei uint64) {
	h.stateDB.AddBalance(addr, uint256.NewInt(wei), tracing.BalanceIncreaseGenesisBalance)
}

func (h *evmHarness) balance(addr common.Address) *big.Int {
	return h.stateDB.GetBalance(addr).ToBig()
}

func (h *evmHarness) newEVM(origin common.Address) *vm.EVM {
	randomHash := common.Hash{}
	return runtime.NewEnv(&runtime.Config{
		ChainConfig: h.chainConfig,
		Origin:      origin,
		BlockNumber: big.NewInt(1),
		Time:        h.currentTime,
		GasLimit:    10_000_000,
		GasPrice:    big.NewInt(0),
		BaseFee:     big.NewInt(0),
		Random:      &randomHash,
		State:       h.stateDB,
	})
}

func (h *evmHarness) create(from common.Address, initCode []byte) (common.Address, []byte, error) {
	evm := h.newEVM(from)
	ret, addr, _, err := evm.Create(from, initCode, vm.NewGasBudget(5_000_000, 5_000_000), uint256.NewInt(0))
	return addr, ret, err
}

func (h *evmHarness) call(from, to common.Address, input []byte, valueWei uint64) ([]byte, error) {
	evm := h.newEVM(from)
	ret, _, err := evm.Call(from, to, input, vm.NewGasBudget(5_000_000, 5_000_000), uint256.NewInt(valueWei))
	return ret, err
}

func TestMatchingDonationCampaign_FullLifecycleInEVM(t *testing.T) {
	const (
		startTime = uint64(1_700_000_000)
		duration  = uint64(3600)
		deadline  = startTime + duration
	)

	creator := common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	destination := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	donor1 := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC")
	donor2 := common.HexToAddress("0x90F79bf6EB2c4f870365E785982E1f101E93b906")
	stranger := common.HexToAddress("0x15d34AAf54267DB7D7c367839AAf71A00a2C6A65")

	h := newEVMHarness(t, startTime)
	h.fund(creator, 10_000_000)
	h.fund(donor1, 10_000_000)
	h.fund(donor2, 10_000_000)
	h.fund(stranger, 10_000_000)

	campaignABI := contracts.MatchingDonationCampaignABI()

	t.Run("constructor rejects zero destination and zero duration", func(t *testing.T) {
		badDestCode, err := contracts.PackDeployMatchingDonationCampaign(common.Address{}, duration)
		if err != nil {
			t.Fatalf("pack deploy: %v", err)
		}
		_, ret, err := h.create(creator, badDestCode)
		if err == nil {
			t.Fatal("expected revert for zero destination")
		}
		if got := contracts.FormatRevertData(ret); got != "InvalidDestination" {
			t.Errorf("expected InvalidDestination, got %q", got)
		}

		badDurCode, err := contracts.PackDeployMatchingDonationCampaign(destination, 0)
		if err != nil {
			t.Fatalf("pack deploy: %v", err)
		}
		_, ret, err = h.create(creator, badDurCode)
		if err == nil {
			t.Fatal("expected revert for zero duration")
		}
		if got := contracts.FormatRevertData(ret); got != "InvalidDuration" {
			t.Errorf("expected InvalidDuration, got %q", got)
		}
	})

	deployCode, err := contracts.PackDeployMatchingDonationCampaign(destination, duration)
	if err != nil {
		t.Fatalf("pack deploy: %v", err)
	}
	campaignAddr, _, err := h.create(creator, deployCode)
	if err != nil {
		t.Fatalf("deploy campaign failed: %v", err)
	}

	endCallData, err := campaignABI.Pack("endCampaign")
	if err != nil {
		t.Fatalf("pack endCampaign: %v", err)
	}
	statusCallData, err := campaignABI.Pack("getStatus")
	if err != nil {
		t.Fatalf("pack getStatus: %v", err)
	}

	// Donate via plain ETH transfers triggering receive().
	if _, err := h.call(donor1, campaignAddr, nil, 1_500); err != nil {
		t.Fatalf("receive() from donor1 failed: %v", err)
	}
	if _, err := h.call(donor2, campaignAddr, nil, 2_500); err != nil {
		t.Fatalf("receive() from donor2 failed: %v", err)
	}

	// Zero-value transfer reverts.
	if ret, err := h.call(donor1, campaignAddr, nil, 0); err == nil {
		t.Fatal("expected zero-value receive() to revert")
	} else if got := contracts.FormatRevertData(ret); got != "ZeroDonation" {
		t.Errorf("expected ZeroDonation, got %q", got)
	}

	// Calling endCampaign before deadline reverts.
	h.currentTime = deadline - 1
	if ret, err := h.call(stranger, campaignAddr, endCallData, 0); err == nil {
		t.Fatal("expected early endCampaign() to revert")
	} else if got := contracts.FormatRevertData(ret); !strings.HasPrefix(got, "CampaignNotEndedYet") {
		t.Errorf("expected CampaignNotEndedYet, got %q", got)
	}

	// Verify status while active.
	rawStatus, err := h.call(stranger, campaignAddr, statusCallData, 0)
	if err != nil {
		t.Fatalf("getStatus failed: %v", err)
	}
	vals, err := campaignABI.Unpack("getStatus", rawStatus)
	if err != nil {
		t.Fatalf("unpack getStatus: %v", err)
	}
	if vals[0].(common.Address) != creator || vals[1].(common.Address) != destination {
		t.Errorf("unexpected creator/destination: %+v", vals)
	}
	if vals[2].(*big.Int).Uint64() != deadline {
		t.Errorf("expected deadline %d, got %v", deadline, vals[2])
	}
	if vals[3].(*big.Int).Uint64() != 4_000 {
		t.Errorf("expected balance=4000, got %v", vals[3])
	}
	if vals[4].(bool) {
		t.Error("expected ended=false before endCampaign")
	}

	// Advance time to deadline: receive() must now fail.
	h.currentTime = deadline
	if ret, err := h.call(donor1, campaignAddr, nil, 500); err == nil {
		t.Fatal("expected receive() at deadline to revert")
	} else if got := contracts.FormatRevertData(ret); !strings.HasPrefix(got, "CampaignExpired") {
		t.Errorf("expected CampaignExpired, got %q", got)
	}

	// Anyone can call endCampaign once deadline is reached; full balance moves to destination.
	if _, err := h.call(stranger, campaignAddr, endCallData, 0); err != nil {
		t.Fatalf("endCampaign at deadline failed: %v", err)
	}

	if got := h.balance(destination).Uint64(); got != 4_000 {
		t.Errorf("expected destination balance 4000, got %d", got)
	}
	if got := h.balance(campaignAddr).Uint64(); got != 0 {
		t.Errorf("expected campaign balance 0 after endCampaign, got %d", got)
	}

	// Calling endCampaign a second time reverts.
	if ret, err := h.call(creator, campaignAddr, endCallData, 0); err == nil {
		t.Fatal("expected second endCampaign() call to revert")
	} else if got := contracts.FormatRevertData(ret); got != "CampaignAlreadyEnded" {
		t.Errorf("expected CampaignAlreadyEnded, got %q", got)
	}

	// Verify final getStatus() shows ended=true and balance=0.
	rawStatus, err = h.call(stranger, campaignAddr, statusCallData, 0)
	if err != nil {
		t.Fatalf("getStatus after end failed: %v", err)
	}
	vals, err = campaignABI.Unpack("getStatus", rawStatus)
	if err != nil {
		t.Fatalf("unpack final getStatus: %v", err)
	}
	if vals[3].(*big.Int).Uint64() != 0 || !vals[4].(bool) {
		t.Errorf("unexpected final status: %+v", vals)
	}
}
