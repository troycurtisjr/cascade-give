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

	callStringGetter := func(method string, args ...any) string {
		t.Helper()
		data, err := campaignABI.Pack(method, args...)
		if err != nil {
			t.Fatalf("pack %s: %v", method, err)
		}
		raw, err := h.call(stranger, campaignAddr, data, 0)
		if err != nil {
			t.Fatalf("call %s: %v", method, err)
		}
		vals, err := campaignABI.Unpack(method, raw)
		if err != nil {
			t.Fatalf("unpack %s: %v", method, err)
		}
		return vals[0].(string)
	}

	balanceOf := func(owner common.Address) uint64 {
		t.Helper()
		data, err := campaignABI.Pack("balanceOf", owner)
		if err != nil {
			t.Fatalf("pack balanceOf: %v", err)
		}
		raw, err := h.call(stranger, campaignAddr, data, 0)
		if err != nil {
			t.Fatalf("call balanceOf: %v", err)
		}
		vals, err := campaignABI.Unpack("balanceOf", raw)
		if err != nil {
			t.Fatalf("unpack balanceOf: %v", err)
		}
		return vals[0].(*big.Int).Uint64()
	}

	ownerOf := func(tokenID uint64) common.Address {
		t.Helper()
		data, err := campaignABI.Pack("ownerOf", new(big.Int).SetUint64(tokenID))
		if err != nil {
			t.Fatalf("pack ownerOf: %v", err)
		}
		raw, err := h.call(stranger, campaignAddr, data, 0)
		if err != nil {
			t.Fatalf("call ownerOf(%d): %v", tokenID, err)
		}
		vals, err := campaignABI.Unpack("ownerOf", raw)
		if err != nil {
			t.Fatalf("unpack ownerOf: %v", err)
		}
		return vals[0].(common.Address)
	}

	supportsInterface := func(ifaceID [4]byte) bool {
		t.Helper()
		data, err := campaignABI.Pack("supportsInterface", ifaceID)
		if err != nil {
			t.Fatalf("pack supportsInterface: %v", err)
		}
		raw, err := h.call(stranger, campaignAddr, data, 0)
		if err != nil {
			t.Fatalf("call supportsInterface: %v", err)
		}
		vals, err := campaignABI.Unpack("supportsInterface", raw)
		if err != nil {
			t.Fatalf("unpack supportsInterface: %v", err)
		}
		return vals[0].(bool)
	}

	// Verify ERC-721 metadata and ERC-165 interface support.
	if got := callStringGetter("name"); got != "CampaignImpact" {
		t.Errorf("expected name CampaignImpact, got %q", got)
	}
	if got := callStringGetter("symbol"); got != "IMPACT" {
		t.Errorf("expected symbol IMPACT, got %q", got)
	}
	if !supportsInterface([4]byte{0x01, 0xff, 0xc9, 0xa7}) { // IERC165
		t.Error("expected supportsInterface(IERC165) == true")
	}
	if !supportsInterface([4]byte{0x80, 0xac, 0x58, 0xcd}) { // IERC721
		t.Error("expected supportsInterface(IERC721) == true")
	}
	if !supportsInterface([4]byte{0x5b, 0x5e, 0x13, 0x9f}) { // IERC721Metadata
		t.Error("expected supportsInterface(IERC721Metadata) == true")
	}
	if supportsInterface([4]byte{0xff, 0xff, 0xff, 0xff}) {
		t.Error("expected supportsInterface(0xffffffff) == false")
	}
	if got := balanceOf(donor1); got != 0 {
		t.Errorf("expected initial balanceOf(donor1) == 0, got %d", got)
	}

	endCallData, err := campaignABI.Pack("endCampaign")
	if err != nil {
		t.Fatalf("pack endCampaign: %v", err)
	}
	statusCallData, err := campaignABI.Pack("getStatus")
	if err != nil {
		t.Fatalf("pack getStatus: %v", err)
	}

	// Donate via plain ETH transfers triggering receive() and minting sequential NFTs.
	if _, err := h.call(donor1, campaignAddr, nil, 1_500); err != nil {
		t.Fatalf("receive() from donor1 failed: %v", err)
	}
	if _, err := h.call(donor2, campaignAddr, nil, 2_500); err != nil {
		t.Fatalf("receive() from donor2 failed: %v", err)
	}
	// Repeat donation from donor1 mints another sequential NFT.
	if _, err := h.call(donor1, campaignAddr, nil, 500); err != nil {
		t.Fatalf("second receive() from donor1 failed: %v", err)
	}

	if got := balanceOf(donor1); got != 2 {
		t.Errorf("expected balanceOf(donor1) == 2, got %d", got)
	}
	if got := balanceOf(donor2); got != 1 {
		t.Errorf("expected balanceOf(donor2) == 1, got %d", got)
	}
	if got := ownerOf(0); got != donor1 {
		t.Errorf("expected ownerOf(0) == donor1, got %s", got.Hex())
	}
	if got := ownerOf(1); got != donor2 {
		t.Errorf("expected ownerOf(1) == donor2, got %s", got.Hex())
	}
	if got := ownerOf(2); got != donor1 {
		t.Errorf("expected ownerOf(2) == donor1, got %s", got.Hex())
	}
	if got := callStringGetter("tokenURI", big.NewInt(0)); got != "" {
		t.Errorf("expected empty tokenURI(0), got %q", got)
	}

	// Zero-value transfer reverts and does not mint a token.
	if ret, err := h.call(donor1, campaignAddr, nil, 0); err == nil {
		t.Fatal("expected zero-value receive() to revert")
	} else if got := contracts.FormatRevertData(ret); got != "ZeroDonation" {
		t.Errorf("expected ZeroDonation, got %q", got)
	}

	// Unminted token ID 3 reverts with OpenZeppelin's ERC721NonexistentToken(3).
	ownerOf3Data, err := campaignABI.Pack("ownerOf", big.NewInt(3))
	if err != nil {
		t.Fatalf("pack ownerOf(3): %v", err)
	}
	if ret, err := h.call(stranger, campaignAddr, ownerOf3Data, 0); err == nil {
		t.Fatal("expected ownerOf(3) to revert for unminted token")
	} else if got := contracts.FormatRevertData(ret); got != "ERC721NonexistentToken(3)" {
		t.Errorf("expected ERC721NonexistentToken(3), got %q", got)
	}

	// Standard ERC-721 transferability: unauthorized caller reverts, owner succeeds.
	transferData, err := campaignABI.Pack("transferFrom", donor1, stranger, big.NewInt(0))
	if err != nil {
		t.Fatalf("pack transferFrom: %v", err)
	}
	if ret, err := h.call(stranger, campaignAddr, transferData, 0); err == nil {
		t.Fatal("expected unauthorized transferFrom to revert")
	} else if got := contracts.FormatRevertData(ret); !strings.HasPrefix(got, "ERC721InsufficientApproval") {
		t.Errorf("expected ERC721InsufficientApproval, got %q", got)
	}
	if _, err := h.call(donor1, campaignAddr, transferData, 0); err != nil {
		t.Fatalf("owner transferFrom failed: %v", err)
	}
	if got := ownerOf(0); got != stranger {
		t.Errorf("expected ownerOf(0) == stranger after transfer, got %s", got.Hex())
	}
	if got := balanceOf(donor1); got != 1 {
		t.Errorf("expected balanceOf(donor1) == 1 after transfer, got %d", got)
	}
	if got := balanceOf(stranger); got != 1 {
		t.Errorf("expected balanceOf(stranger) == 1 after transfer, got %d", got)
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
	if vals[3].(*big.Int).Uint64() != 4_500 {
		t.Errorf("expected balance=4500, got %v", vals[3])
	}
	if vals[4].(bool) {
		t.Error("expected ended=false before endCampaign")
	}

	// Advance time to deadline: receive() must now fail and not mint token 3.
	h.currentTime = deadline
	if ret, err := h.call(donor1, campaignAddr, nil, 500); err == nil {
		t.Fatal("expected receive() at deadline to revert")
	} else if got := contracts.FormatRevertData(ret); !strings.HasPrefix(got, "CampaignExpired") {
		t.Errorf("expected CampaignExpired, got %q", got)
	}
	if _, err := h.call(stranger, campaignAddr, ownerOf3Data, 0); err == nil {
		t.Fatal("expected token 3 to remain unminted after expired donation attempt")
	}

	// Anyone can call endCampaign once deadline is reached; full balance moves to destination.
	if _, err := h.call(stranger, campaignAddr, endCallData, 0); err != nil {
		t.Fatalf("endCampaign at deadline failed: %v", err)
	}

	if got := h.balance(destination).Uint64(); got != 4_500 {
		t.Errorf("expected destination balance 4500, got %d", got)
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

	// Verify final getStatus() shows ended=true and balance=0, and minted NFTs remain intact.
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
	if got := ownerOf(0); got != stranger {
		t.Errorf("expected ownerOf(0) == stranger after endCampaign, got %s", got.Hex())
	}
	if got := ownerOf(1); got != donor2 {
		t.Errorf("expected ownerOf(1) == donor2 after endCampaign, got %s", got.Hex())
	}
	if got := ownerOf(2); got != donor1 {
		t.Errorf("expected ownerOf(2) == donor1 after endCampaign, got %s", got.Hex())
	}
}
