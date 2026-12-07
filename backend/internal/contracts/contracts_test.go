package contracts_test

import (
	"encoding/binary"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/state"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/core/vm/runtime"
	"github.com/ethereum/go-ethereum/params"
	"github.com/holiman/uint256"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

type evmHarness struct {
	t           *testing.T
	stateDB     *state.StateDB
	chainConfig *params.ChainConfig
	currentTime uint64
	blockNumber uint64
	txCounter   uint64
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
		blockNumber: 1,
	}
}

func (h *evmHarness) nextTxContext() common.Hash {
	h.txCounter++
	var txHash common.Hash
	binary.BigEndian.PutUint64(txHash[24:], h.txCounter)
	h.stateDB.SetTxContext(txHash, int(h.txCounter), 0)
	return txHash
}

func (h *evmHarness) newEVM(origin common.Address) *vm.EVM {
	randomHash := common.Hash{}
	return runtime.NewEnv(&runtime.Config{
		ChainConfig: h.chainConfig,
		Origin:      origin,
		BlockNumber: new(big.Int).SetUint64(h.blockNumber),
		Time:        h.currentTime,
		GasLimit:    15_000_000,
		GasPrice:    big.NewInt(0),
		BaseFee:     big.NewInt(0),
		Random:      &randomHash,
		State:       h.stateDB,
	})
}

func (h *evmHarness) create(from common.Address, initCode []byte) (common.Address, []*types.Log, []byte, error) {
	txHash := h.nextTxContext()
	evm := h.newEVM(from)
	ret, addr, _, err := evm.Create(from, initCode, vm.NewGasBudget(10_000_000, 10_000_000), uint256.NewInt(0))
	var blockHash common.Hash
	binary.BigEndian.PutUint64(blockHash[24:], h.blockNumber)
	logs := h.stateDB.GetLogs(txHash, h.blockNumber, blockHash, h.currentTime)
	return addr, logs, ret, err
}

func (h *evmHarness) call(from, to common.Address, input []byte) ([]byte, []*types.Log, error) {
	txHash := h.nextTxContext()
	evm := h.newEVM(from)
	ret, _, err := evm.Call(from, to, input, vm.NewGasBudget(10_000_000, 10_000_000), uint256.NewInt(0))
	var blockHash common.Hash
	binary.BigEndian.PutUint64(blockHash[24:], h.blockNumber)
	logs := h.stateDB.GetLogs(txHash, h.blockNumber, blockHash, h.currentTime)
	return ret, logs, err
}

func (h *evmHarness) mustCall(from, to common.Address, input []byte) ([]byte, []*types.Log) {
	h.t.Helper()
	ret, logs, err := h.call(from, to, input)
	if err != nil {
		h.t.Fatalf("EVM call failed: %v (decoded: %v)", err, contracts.DecodeRevert(ret))
	}
	return ret, logs
}

func (h *evmHarness) expectRevert(from, to common.Address, input []byte, wantSubstring string) {
	h.t.Helper()
	ret, _, err := h.call(from, to, input)
	if err == nil {
		h.t.Fatalf("expected call to revert containing %q, but succeeded", wantSubstring)
	}
	decoded := contracts.DecodeRevert(ret)
	if !errors.Is(decoded, domain.ErrExecutionReverted) {
		h.t.Fatalf("expected DecodeRevert to wrap ErrExecutionReverted, got %v", decoded)
	}
	if !strings.Contains(decoded.Error(), wantSubstring) {
		h.t.Fatalf("expected revert containing %q, got %q", wantSubstring, decoded.Error())
	}
}

func (h *evmHarness) expectCreateRevert(from common.Address, initCode []byte, wantSubstring string) {
	h.t.Helper()
	_, _, ret, err := h.create(from, initCode)
	if err == nil {
		h.t.Fatalf("expected contract creation to revert containing %q, but succeeded", wantSubstring)
	}
	decoded := contracts.DecodeRevert(ret)
	if !errors.Is(decoded, domain.ErrExecutionReverted) {
		h.t.Fatalf("expected DecodeRevert to wrap ErrExecutionReverted, got %v", decoded)
	}
	if !strings.Contains(decoded.Error(), wantSubstring) {
		h.t.Fatalf("expected create revert containing %q, got %q", wantSubstring, decoded.Error())
	}
}

const (
	lifecycleStartTime = uint64(1_750_000_000)
	lifecycleEndTime   = lifecycleStartTime + 3600
)

var (
	cgtAdmin     = common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	org          = common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	beneficiary  = common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC")
	donor1       = common.HexToAddress("0x90F79bf6EB2c4f870365E785982E1f101E93b906")
	donor2       = common.HexToAddress("0x15d34AAf54267DB7D7c367839AAf71A00a2C6A65")
	matcherA     = common.HexToAddress("0x9965507D1a55bcC2695C58ba16FB37d819B0A4dc")
	matcherB     = common.HexToAddress("0x976EA74026E726554dB657fA54763abd0C3a0aa9")
	stranger     = common.HexToAddress("0x14dC79964da2C08b23698B3D3cc7Ca32193d9955")
	nftRecipient = common.HexToAddress("0x23618e81E3f5cdF7f54C3d65f7FBc0aBf5B21E8f")
)

func TestCGT_DeployMetadataAndMint(t *testing.T) {
	h, cgtAddr := setupCGT(t)
	for _, account := range []common.Address{donor1, donor2, matcherA, matcherB} {
		if got := balanceOfCGT(t, h, cgtAddr, account); got != 500 {
			t.Fatalf("expected balance 500 for %s, got %d", account.Hex(), got)
		}
	}
}

// setupCGT deploys the CascadeGiveToken, verifies its metadata and owner-only
// minting, and mints 500 CGT to each donor/matcher account.
func setupCGT(t *testing.T) (*evmHarness, common.Address) {
	t.Helper()

	// Note: All accounts start with 0 ETH, matching zero-gas Besu behavior.
	h := newEVMHarness(t, lifecycleStartTime)
	codec := contracts.NewCodec()

	// 1. Deploy CascadeGiveToken (CGT) and verify metadata & owner-only minting.
	cgtDeployData, err := contracts.PackDeployCGT()
	if err != nil {
		t.Fatalf("PackDeployCGT: %v", err)
	}
	cgtAddr, _, ret, err := h.create(cgtAdmin, cgtDeployData)
	if err != nil {
		t.Fatalf("deploy CGT: %v (%v)", err, codec.DecodeRevert(ret))
	}

	if got := callCGTString(t, h, cgtAddr, "name"); got != "Cascade Give Token" {
		t.Fatalf("expected token name 'Cascade Give Token', got %q", got)
	}
	if got := callCGTString(t, h, cgtAddr, "symbol"); got != "CGT" {
		t.Fatalf("expected token symbol 'CGT', got %q", got)
	}

	// Non-owner mint reverts with OwnableUnauthorizedAccount.
	unauthMint, err := contracts.PackMintCGT(stranger, big.NewInt(100))
	if err != nil {
		t.Fatalf("PackMintCGT: %v", err)
	}
	h.expectRevert(stranger, cgtAddr, unauthMint, "OwnableUnauthorizedAccount("+stranger.Hex()+")")

	mintCGT(t, h, cgtAddr, donor1, 500)
	mintCGT(t, h, cgtAddr, donor2, 500)
	mintCGT(t, h, cgtAddr, matcherA, 500)
	mintCGT(t, h, cgtAddr, matcherB, 500)

	return h, cgtAddr
}

func callCGTString(t *testing.T, h *evmHarness, cgtAddr common.Address, method string) string {
	t.Helper()
	cgtABI := contracts.CascadeGiveTokenABI()
	data, err := cgtABI.Pack(method)
	if err != nil {
		t.Fatalf("pack %s: %v", method, err)
	}
	out, _ := h.mustCall(stranger, cgtAddr, data)
	vals, err := cgtABI.Unpack(method, out)
	if err != nil {
		t.Fatalf("unpack %s: %v", method, err)
	}
	return vals[0].(string)
}

func mintCGT(t *testing.T, h *evmHarness, cgtAddr, to common.Address, amount int64) {
	t.Helper()
	data, err := contracts.PackMintCGT(to, big.NewInt(amount))
	if err != nil {
		t.Fatalf("PackMintCGT: %v", err)
	}
	h.mustCall(cgtAdmin, cgtAddr, data)
}

func balanceOfCGT(t *testing.T, h *evmHarness, cgtAddr, account common.Address) int64 {
	t.Helper()
	data, err := contracts.PackBalanceOfERC20(account)
	if err != nil {
		t.Fatalf("PackBalanceOfERC20: %v", err)
	}
	out, _ := h.mustCall(stranger, cgtAddr, data)
	bal, err := contracts.UnpackBalanceOfERC20(out)
	if err != nil {
		t.Fatalf("UnpackBalanceOfERC20: %v", err)
	}
	return bal.Int64()
}

func approveCGT(t *testing.T, h *evmHarness, cgtAddr, owner, spender common.Address, amount int64) {
	t.Helper()
	data, err := contracts.PackApproveERC20(spender, big.NewInt(amount))
	if err != nil {
		t.Fatalf("PackApproveERC20: %v", err)
	}
	h.mustCall(owner, cgtAddr, data)
}

func TestCampaign_ConstructorErrors(t *testing.T) {
	h, cgtAddr := setupCGT(t)
	codec := contracts.NewCodec()

	nftABI := contracts.CampaignImpactNFTABI()
	nftBin := contracts.CampaignImpactNFTBytecode()
	badNFTOwnerArgs, _ := nftABI.Pack("", common.Address{}, cgtAddr)
	h.expectCreateRevert(org, append(append([]byte(nil), nftBin...), badNFTOwnerArgs...), "OwnableInvalidOwner")
	badNFTCampaignArgs, _ := nftABI.Pack("", org, common.Address{})
	h.expectCreateRevert(org, append(append([]byte(nil), nftBin...), badNFTCampaignArgs...), "ZeroAddress()")

	badZeroToken, _ := codec.PackDeployCampaign(common.Address{}, lifecycleEndTime, beneficiary)
	h.expectCreateRevert(org, badZeroToken, "ZeroAddress()")

	badZeroBeneficiary, _ := codec.PackDeployCampaign(cgtAddr, lifecycleEndTime, common.Address{})
	h.expectCreateRevert(org, badZeroBeneficiary, "ZeroAddress()")

	badPastEndTime, _ := codec.PackDeployCampaign(cgtAddr, lifecycleStartTime, beneficiary)
	h.expectCreateRevert(org, badPastEndTime, "InvalidEndTime()")

	// A valid deployment and its getters are exercised by deployCampaign.
	deployCampaign(t, h, cgtAddr)
}

// deployCampaign deploys a Campaign for the lifecycle fixtures and verifies its
// getters plus CampaignImpactNFT ownership.
func deployCampaign(t *testing.T, h *evmHarness, cgtAddr common.Address) (common.Address, common.Address) {
	t.Helper()
	codec := contracts.NewCodec()

	campaignDeployData, err := codec.PackDeployCampaign(cgtAddr, lifecycleEndTime, beneficiary)
	if err != nil {
		t.Fatalf("PackDeployCampaign: %v", err)
	}
	campaignAddr, _, ret, err := h.create(org, campaignDeployData)
	if err != nil {
		t.Fatalf("deploy Campaign: %v (%v)", err, codec.DecodeRevert(ret))
	}

	// Read Campaign getters and verify CampaignImpactNFT ownership belongs to Org.
	impactNFTCall, err := codec.PackImpactNFT()
	if err != nil {
		t.Fatalf("PackImpactNFT: %v", err)
	}
	impactNFTOut, _ := h.mustCall(stranger, campaignAddr, impactNFTCall)
	nftAddr, err := codec.UnpackImpactNFT(impactNFTOut)
	if err != nil {
		t.Fatalf("UnpackImpactNFT: %v", err)
	}
	if nftAddr == (common.Address{}) {
		t.Fatal("expected non-zero CampaignImpactNFT address")
	}

	nftOwnerCall, _ := contracts.PackNFTOwner()
	nftOwnerOut, _ := h.mustCall(stranger, nftAddr, nftOwnerCall)
	nftOwner, err := contracts.UnpackNFTOwner(nftOwnerOut)
	if err != nil {
		t.Fatalf("UnpackNFTOwner: %v", err)
	}
	if nftOwner != org {
		t.Fatalf("expected CampaignImpactNFT owner %s, got %s", org.Hex(), nftOwner.Hex())
	}

	campaignABI := contracts.CampaignABI()
	tokenGetter, _ := campaignABI.Pack("token")
	tokenOut, _ := h.mustCall(stranger, campaignAddr, tokenGetter)
	tokenVals, _ := campaignABI.Unpack("token", tokenOut)
	if tokenVals[0].(common.Address) != cgtAddr {
		t.Fatalf("expected Campaign.token() == %s, got %v", cgtAddr.Hex(), tokenVals[0])
	}

	endTimeGetter, _ := campaignABI.Pack("endTime")
	endTimeOut, _ := h.mustCall(stranger, campaignAddr, endTimeGetter)
	endTimeVals, _ := campaignABI.Unpack("endTime", endTimeOut)
	if endTimeVals[0].(uint64) != lifecycleEndTime {
		t.Fatalf("expected Campaign.endTime() == %d, got %v", lifecycleEndTime, endTimeVals[0])
	}

	beneficiaryGetter, _ := campaignABI.Pack("beneficiary")
	beneficiaryOut, _ := h.mustCall(stranger, campaignAddr, beneficiaryGetter)
	beneficiaryVals, _ := campaignABI.Unpack("beneficiary", beneficiaryOut)
	if beneficiaryVals[0].(common.Address) != beneficiary {
		t.Fatalf("expected Campaign.beneficiary() == %s, got %v", beneficiary.Hex(), beneficiaryVals[0])
	}

	return campaignAddr, nftAddr
}

func TestCampaign_MatchingAndSettlement(t *testing.T) {
	h, cgtAddr := setupCGT(t)
	campaignAddr, nftAddr := deployCampaign(t, h, cgtAddr)
	codec := contracts.NewCodec()

	zeroMatchCall, _ := codec.PackRegisterMatchingDonor(big.NewInt(0))
	h.expectRevert(matcherA, campaignAddr, zeroMatchCall, "ZeroAmount()")

	// Insufficient allowance reverts with ERC20InsufficientAllowance.
	match100Call, _ := codec.PackRegisterMatchingDonor(big.NewInt(100))
	h.expectRevert(matcherA, campaignAddr, match100Call, "ERC20InsufficientAllowance")

	// Approve + register matcherA (100 CGT, will be partially matched: 80 matched, 20 refunded).
	approveCGT(t, h, cgtAddr, matcherA, campaignAddr, 100)
	allowanceCall, _ := contracts.PackAllowanceERC20(matcherA, campaignAddr)
	allowanceOut, _ := h.mustCall(stranger, cgtAddr, allowanceCall)
	allowanceVal, err := contracts.UnpackAllowanceERC20(allowanceOut)
	if err != nil || allowanceVal.Int64() != 100 {
		t.Fatalf("expected allowance 100, got %v (err=%v)", allowanceVal, err)
	}

	_, matchALogs := h.mustCall(matcherA, campaignAddr, match100Call)
	var foundNewMatcherA bool
	for _, l := range matchALogs {
		if l.Address == campaignAddr {
			ev, err := codec.ParseCampaignLog(*l)
			if err != nil {
				t.Fatalf("ParseCampaignLog(NewMatchingDonor): %v", err)
			}
			if ev.Type != domain.CampaignEventNewMatchingDonor || ev.Donor != matcherA || ev.Amount.Int64() != 100 {
				t.Fatalf("unexpected NewMatchingDonor event: %+v", ev)
			}
			foundNewMatcherA = true
		}
	}
	if !foundNewMatcherA {
		t.Fatal("expected NewMatchingDonor log from Campaign")
	}

	compCall, _ := contracts.PackMatchingCommitment(matcherA)
	compOut, _ := h.mustCall(stranger, campaignAddr, compCall)
	compVal, _ := contracts.UnpackMatchingCommitment(compOut)
	if compVal.Int64() != 100 {
		t.Fatalf("expected matchingCommitments(matcherA) == 100, got %s", compVal.String())
	}

	// Duplicate registration by matcherA reverts with MatchingDonorAlreadyRegistered.
	approveCGT(t, h, cgtAddr, matcherA, campaignAddr, 50)
	match50Call, _ := codec.PackRegisterMatchingDonor(big.NewInt(50))
	h.expectRevert(matcherA, campaignAddr, match50Call, "MatchingDonorAlreadyRegistered()")

	// Approve + register matcherB (50 CGT, will be fully matched: 50 matched, 0 refunded).
	approveCGT(t, h, cgtAddr, matcherB, campaignAddr, 50)
	h.mustCall(matcherB, campaignAddr, match50Call)

	if got := balanceOfCGT(t, h, cgtAddr, campaignAddr); got != 150 {
		t.Fatalf("expected Campaign escrow balance 150, got %d", got)
	}

	// Donate validations & flows: donor1 donates 60, donor2 donates 20 -> totalDonated = 80.
	zeroDonateCall, _ := codec.PackDonate(big.NewInt(0))
	h.expectRevert(donor1, campaignAddr, zeroDonateCall, "ZeroAmount()")

	donate60Call, _ := codec.PackDonate(big.NewInt(60))
	h.expectRevert(donor1, campaignAddr, donate60Call, "ERC20InsufficientAllowance")

	approveCGT(t, h, cgtAddr, donor1, campaignAddr, 60)
	_, donate1Logs := h.mustCall(donor1, campaignAddr, donate60Call)
	var foundDonate1 bool
	for _, l := range donate1Logs {
		if l.Address == campaignAddr {
			ev, err := codec.ParseCampaignLog(*l)
			if err != nil {
				t.Fatalf("ParseCampaignLog(Donation): %v", err)
			}
			if ev.Type != domain.CampaignEventDonation || ev.Donor != donor1 || ev.Amount.Int64() != 60 {
				t.Fatalf("unexpected Donation event: %+v", ev)
			}
			foundDonate1 = true
		}
	}
	if !foundDonate1 {
		t.Fatal("expected Donation log from Campaign")
	}

	approveCGT(t, h, cgtAddr, donor2, campaignAddr, 20)
	donate20Call, _ := codec.PackDonate(big.NewInt(20))
	h.mustCall(donor2, campaignAddr, donate20Call)

	// Donations move directly to beneficiary, leaving escrow at 150.
	if got := balanceOfCGT(t, h, cgtAddr, beneficiary); got != 80 {
		t.Fatalf("expected beneficiary balance 80 before settlement, got %d", got)
	}
	if got := balanceOfCGT(t, h, cgtAddr, campaignAddr); got != 150 {
		t.Fatalf("expected Campaign escrow balance 150 before settlement, got %d", got)
	}
	totalDonatedCall, _ := contracts.PackTotalDonated()
	totalDonatedOut, _ := h.mustCall(stranger, campaignAddr, totalDonatedCall)
	totalDonated, _ := contracts.UnpackTotalDonated(totalDonatedOut)
	if totalDonated.Int64() != 80 {
		t.Fatalf("expected totalDonated 80, got %s", totalDonated.String())
	}

	// 4. Pre-endTime restrictions: endCampaign, settleMatchingDonation, and ImpactNFT.mint must revert.
	h.currentTime = lifecycleEndTime - 1
	endCall, _ := codec.PackEndCampaign()
	h.expectRevert(stranger, campaignAddr, endCall, "CampaignNotYetEnded()")

	settleACall, _ := codec.PackSettleMatchingDonation(matcherA)
	h.expectRevert(stranger, campaignAddr, settleACall, "CampaignNotYetEnded()")

	mintD1ACall, _ := codec.PackMintImpactNFT(donor1, matcherA, big.NewInt(60))
	h.expectRevert(org, nftAddr, mintD1ACall, "CampaignNotEnded()")

	// 5. Advance timestamp past endTime; verify post-endTime donation/matching rejections and third-party settlements.
	h.currentTime = lifecycleEndTime
	h.blockNumber = 10

	approveCGT(t, h, cgtAddr, donor1, campaignAddr, 10)
	donate10Call, _ := codec.PackDonate(big.NewInt(10))
	h.expectRevert(donor1, campaignAddr, donate10Call, "CampaignAlreadyEnded()")
	h.expectRevert(stranger, campaignAddr, match50Call, "CampaignAlreadyEnded()")

	// Third-party stranger settles matcherA (commitment=100, totalDonated=80 -> matched=80, refunded=20).
	_, settleALogs := h.mustCall(stranger, campaignAddr, settleACall)
	var sawEnded, sawSettledA bool
	for _, l := range settleALogs {
		if l.Address != campaignAddr {
			continue
		}
		ev, err := codec.ParseCampaignLog(*l)
		if err != nil {
			t.Fatalf("ParseCampaignLog during settleA: %v", err)
		}
		switch ev.Type {
		case domain.CampaignEventEnded:
			sawEnded = true
		case domain.CampaignEventMatchingSettled:
			if ev.MatchingDonor != matcherA || ev.Matched.Int64() != 80 || ev.Refunded.Int64() != 20 {
				t.Fatalf("unexpected MatchingDonationSettled for matcherA: %+v", ev)
			}
			sawSettledA = true
		}
	}
	if !sawEnded || !sawSettledA {
		t.Fatalf("expected both CampaignEnded (%v) and MatchingDonationSettled (%v)", sawEnded, sawSettledA)
	}

	// Campaign is now ended; calling endCampaign() again is an idempotent no-op with zero logs.
	endedCall, _ := contracts.PackCampaignEnded()
	endedOut, _ := h.mustCall(stranger, campaignAddr, endedCall)
	endedFlag, _ := contracts.UnpackCampaignEnded(endedOut)
	if !endedFlag {
		t.Fatal("expected ended() == true after settleMatchingDonation")
	}
	_, idempotentEndLogs := h.mustCall(stranger, campaignAddr, endCall)
	if len(idempotentEndLogs) != 0 {
		t.Fatalf("expected 0 logs on idempotent endCampaign, got %d", len(idempotentEndLogs))
	}

	// Re-settling matcherA or settling unregistered stranger reverts with NoMatchingCommitment.
	h.expectRevert(stranger, campaignAddr, settleACall, "NoMatchingCommitment()")
	settleStrangerCall, _ := codec.PackSettleMatchingDonation(stranger)
	h.expectRevert(stranger, campaignAddr, settleStrangerCall, "NoMatchingCommitment()")

	// Third-party stranger settles matcherB (commitment=50, totalDonated=80 -> full match: matched=50, refunded=0).
	settleBCall, _ := codec.PackSettleMatchingDonation(matcherB)
	_, settleBLogs := h.mustCall(stranger, campaignAddr, settleBCall)
	var sawSettledB bool
	for _, l := range settleBLogs {
		if l.Address == campaignAddr {
			ev, err := codec.ParseCampaignLog(*l)
			if err != nil {
				t.Fatalf("ParseCampaignLog during settleB: %v", err)
			}
			if ev.Type == domain.CampaignEventEnded {
				t.Fatal("did not expect duplicate CampaignEnded event on second settlement")
			}
			if ev.Type == domain.CampaignEventMatchingSettled {
				if ev.MatchingDonor != matcherB || ev.Matched.Int64() != 50 || ev.Refunded.Int64() != 0 {
					t.Fatalf("unexpected MatchingDonationSettled for matcherB: %+v", ev)
				}
				sawSettledB = true
			}
		}
	}
	if !sawSettledB {
		t.Fatal("expected MatchingDonationSettled log for matcherB")
	}

	// Verify final CGT balances:
	// beneficiary = 80 (direct donations) + 80 (matcherA) + 50 (matcherB) = 210
	// matcherA = 500 - 100 + 20 = 420
	// matcherB = 500 - 50 + 0 = 450
	// campaign escrow = 0
	if got := balanceOfCGT(t, h, cgtAddr, beneficiary); got != 210 {
		t.Fatalf("expected beneficiary balance 210, got %d", got)
	}
	if got := balanceOfCGT(t, h, cgtAddr, matcherA); got != 420 {
		t.Fatalf("expected matcherA balance 420, got %d", got)
	}
	if got := balanceOfCGT(t, h, cgtAddr, matcherB); got != 450 {
		t.Fatalf("expected matcherB balance 450, got %d", got)
	}
	if got := balanceOfCGT(t, h, cgtAddr, campaignAddr); got != 0 {
		t.Fatalf("expected Campaign escrow balance 0 after all settlements, got %d", got)
	}
}

// setupSettledCampaign builds the lifecycle fixtures up to a fully settled
// campaign: matcherA is partially matched (80/20) and matcherB fully matched.
func setupSettledCampaign(t *testing.T) (*evmHarness, common.Address, common.Address) {
	t.Helper()
	codec := contracts.NewCodec()

	h, cgtAddr := setupCGT(t)
	campaignAddr, nftAddr := deployCampaign(t, h, cgtAddr)

	match100Call, _ := codec.PackRegisterMatchingDonor(big.NewInt(100))
	approveCGT(t, h, cgtAddr, matcherA, campaignAddr, 100)
	h.mustCall(matcherA, campaignAddr, match100Call)

	match50Call, _ := codec.PackRegisterMatchingDonor(big.NewInt(50))
	approveCGT(t, h, cgtAddr, matcherB, campaignAddr, 50)
	h.mustCall(matcherB, campaignAddr, match50Call)

	donate60Call, _ := codec.PackDonate(big.NewInt(60))
	approveCGT(t, h, cgtAddr, donor1, campaignAddr, 60)
	h.mustCall(donor1, campaignAddr, donate60Call)

	donate20Call, _ := codec.PackDonate(big.NewInt(20))
	approveCGT(t, h, cgtAddr, donor2, campaignAddr, 20)
	h.mustCall(donor2, campaignAddr, donate20Call)

	h.currentTime = lifecycleEndTime
	h.blockNumber = 10

	settleACall, _ := codec.PackSettleMatchingDonation(matcherA)
	h.mustCall(stranger, campaignAddr, settleACall)
	settleBCall, _ := codec.PackSettleMatchingDonation(matcherB)
	h.mustCall(stranger, campaignAddr, settleBCall)

	return h, campaignAddr, nftAddr
}

func TestNFT_MintBurnTransferAndRemint(t *testing.T) {
	codec := contracts.NewCodec()
	h, _, nftAddr := setupSettledCampaign(t)

	nftABI := contracts.CampaignImpactNFTABI()
	mintD1ACall, _ := codec.PackMintImpactNFT(donor1, matcherA, big.NewInt(60))

	// Minting is restricted to the owning organization.
	h.expectRevert(stranger, nftAddr, mintD1ACall, "OwnableUnauthorizedAccount("+stranger.Hex()+")")

	badMintZeroDonor, _ := codec.PackMintImpactNFT(common.Address{}, matcherA, big.NewInt(60))
	h.expectRevert(org, nftAddr, badMintZeroDonor, "ZeroAddress()")

	badMintZeroMatcher, _ := codec.PackMintImpactNFT(donor1, common.Address{}, big.NewInt(60))
	h.expectRevert(org, nftAddr, badMintZeroMatcher, "ZeroAddress()")

	badMintZeroAmt, _ := codec.PackMintImpactNFT(donor1, matcherA, big.NewInt(0))
	h.expectRevert(org, nftAddr, badMintZeroAmt, "ZeroAmount()")

	// Org mints token #1 for (donor1, matcherA, 60).
	_, mint1Logs := h.mustCall(org, nftAddr, mintD1ACall)
	var mintedEv *domain.ImpactMintedEvent
	for _, l := range mint1Logs {
		if l.Address == nftAddr && len(l.Topics) == 4 && l.Topics[0] == nftABI.Events["ImpactMinted"].ID {
			ev, err := codec.ParseImpactMinted(*l)
			if err != nil {
				t.Fatalf("ParseImpactMinted: %v", err)
			}
			mintedEv = ev
		}
	}
	if mintedEv == nil {
		t.Fatal("expected ImpactMinted log")
	}
	if mintedEv.TokenID.Int64() != 1 || mintedEv.Donor != donor1 || mintedEv.MatchingDonor != matcherA || mintedEv.ImpactAmount.Int64() != 60 {
		t.Fatalf("unexpected ImpactMinted event: %+v", mintedEv)
	}

	// Verify on-chain ImpactData and ownerOf(1).
	ownerOf1Call, _ := contracts.PackOwnerOfNFT(big.NewInt(1))
	ownerOf1Out, _ := h.mustCall(stranger, nftAddr, ownerOf1Call)
	ownerOf1, _ := contracts.UnpackOwnerOfNFT(ownerOf1Out)
	if ownerOf1 != donor1 {
		t.Fatalf("expected ownerOf(1) == %s, got %s", donor1.Hex(), ownerOf1.Hex())
	}

	impact1Call, _ := contracts.PackImpactData(big.NewInt(1))
	impact1Out, _ := h.mustCall(stranger, nftAddr, impact1Call)
	impact1, err := contracts.UnpackImpactData(impact1Out)
	if err != nil {
		t.Fatalf("UnpackImpactData(1): %v", err)
	}
	if impact1.Donor != donor1 || impact1.MatchingDonor != matcherA || impact1.ImpactAmount.Int64() != 60 {
		t.Fatalf("unexpected impactData(1): %+v", impact1)
	}

	// Org mints token #2 for (donor2, matcherA, 20) and token #3 for (donor1, matcherB, 50).
	mintD2ACall, _ := codec.PackMintImpactNFT(donor2, matcherA, big.NewInt(20))
	h.mustCall(org, nftAddr, mintD2ACall)
	mintD1BCall, _ := codec.PackMintImpactNFT(donor1, matcherB, big.NewInt(50))
	h.mustCall(org, nftAddr, mintD1BCall)

	// Duplicate (donor1, matcherA) mint must revert with DuplicateImpactNFT(donor1, matcherA).
	h.expectRevert(org, nftAddr, mintD1ACall, "DuplicateImpactNFT("+donor1.Hex()+", "+matcherA.Hex()+")")

	// Standard ERC-721 owner transfer: stranger reverts, donor1 succeeds transferring token #1 to nftRecipient.
	transfer1Call, _ := contracts.PackTransferFromNFT(donor1, nftRecipient, big.NewInt(1))
	h.expectRevert(stranger, nftAddr, transfer1Call, "ERC721InsufficientApproval")
	h.mustCall(donor1, nftAddr, transfer1Call)

	ownerOf1Out, _ = h.mustCall(stranger, nftAddr, ownerOf1Call)
	ownerOf1, _ = contracts.UnpackOwnerOfNFT(ownerOf1Out)
	if ownerOf1 != nftRecipient {
		t.Fatalf("expected ownerOf(1) == %s after transfer, got %s", nftRecipient.Hex(), ownerOf1.Hex())
	}

	// Burn validations: non-owner cannot burn; nonexistent token reverts; Org burn clears duplicate lock and allows re-mint.
	burn1Call, _ := codec.PackBurnImpactNFT(big.NewInt(1))
	h.expectRevert(nftRecipient, nftAddr, burn1Call, "OwnableUnauthorizedAccount("+nftRecipient.Hex()+")")

	burn999Call, _ := codec.PackBurnImpactNFT(big.NewInt(999))
	h.expectRevert(org, nftAddr, burn999Call, "ERC721NonexistentToken(999)")

	_, burnLogs := h.mustCall(org, nftAddr, burn1Call)
	var sawImpactBurned bool
	impactBurnedTopic := nftABI.Events["ImpactBurned"].ID
	for _, l := range burnLogs {
		if l.Address == nftAddr && len(l.Topics) == 4 && l.Topics[0] == impactBurnedTopic {
			burnedTokenID := new(big.Int).SetBytes(l.Topics[1].Bytes())
			burnedDonor := common.BytesToAddress(l.Topics[2].Bytes())
			burnedMatcher := common.BytesToAddress(l.Topics[3].Bytes())
			if burnedTokenID.Int64() != 1 || burnedDonor != donor1 || burnedMatcher != matcherA {
				t.Fatalf("unexpected ImpactBurned topics: id=%s donor=%s matcher=%s", burnedTokenID, burnedDonor.Hex(), burnedMatcher.Hex())
			}
			sawImpactBurned = true
		}
	}
	if !sawImpactBurned {
		t.Fatal("expected ImpactBurned event log")
	}

	h.expectRevert(stranger, nftAddr, ownerOf1Call, "ERC721NonexistentToken(1)")

	impact1ClearedOut, _ := h.mustCall(stranger, nftAddr, impact1Call)
	impact1Cleared, err := contracts.UnpackImpactData(impact1ClearedOut)
	if err != nil {
		t.Fatalf("UnpackImpactData(1) after burn: %v", err)
	}
	if impact1Cleared.Donor != (common.Address{}) || impact1Cleared.MatchingDonor != (common.Address{}) || impact1Cleared.ImpactAmount.Sign() != 0 {
		t.Fatalf("expected deleted impactData(1) after burn, got %+v", impact1Cleared)
	}

	activeCall, _ := contracts.PackHasActiveImpactNFT(donor1, matcherA)
	activeOut, _ := h.mustCall(stranger, nftAddr, activeCall)
	active, _ := contracts.UnpackHasActiveImpactNFT(activeOut)
	if active {
		t.Fatal("expected hasActiveImpactNFT(donor1, matcherA) == false after burn")
	}

	// Re-minting (donor1, matcherA, 60) now succeeds as token #4.
	mintD1ARemintCall, _ := codec.PackMintImpactNFT(donor1, matcherA, big.NewInt(60))
	_, remintLogs := h.mustCall(org, nftAddr, mintD1ARemintCall)
	var remintedID *big.Int
	for _, l := range remintLogs {
		if l.Address == nftAddr && len(l.Topics) == 4 && l.Topics[0] == nftABI.Events["ImpactMinted"].ID {
			ev, err := codec.ParseImpactMinted(*l)
			if err != nil {
				t.Fatalf("ParseImpactMinted on re-mint: %v", err)
			}
			remintedID = ev.TokenID
		}
	}
	if remintedID == nil || remintedID.Int64() != 4 {
		t.Fatalf("expected re-minted tokenId 4, got %v", remintedID)
	}
}

func TestCampaign_ZeroDonationsFullRefundInEVM(t *testing.T) {
	const (
		startTime = uint64(1_800_000_000)
		endTime   = startTime + 600
	)

	cgtAdmin := common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	org := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	beneficiary := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC")
	matcher := common.HexToAddress("0x9965507D1a55bcC2695C58ba16FB37d819B0A4dc")
	caller := common.HexToAddress("0x14dC79964da2C08b23698B3D3cc7Ca32193d9955")

	h := newEVMHarness(t, startTime)
	codec := contracts.NewCodec()

	cgtDeploy, _ := contracts.PackDeployCGT()
	cgtAddr, _, _, err := h.create(cgtAdmin, cgtDeploy)
	if err != nil {
		t.Fatalf("deploy CGT: %v", err)
	}

	mintData, _ := contracts.PackMintCGT(matcher, big.NewInt(250))
	h.mustCall(cgtAdmin, cgtAddr, mintData)

	campaignDeploy, _ := codec.PackDeployCampaign(cgtAddr, endTime, beneficiary)
	campaignAddr, _, _, err := h.create(org, campaignDeploy)
	if err != nil {
		t.Fatalf("deploy Campaign: %v", err)
	}

	approveData, _ := contracts.PackApproveERC20(campaignAddr, big.NewInt(250))
	h.mustCall(matcher, cgtAddr, approveData)
	regData, _ := codec.PackRegisterMatchingDonor(big.NewInt(250))
	h.mustCall(matcher, campaignAddr, regData)

	// Advance past endTime with zero donations; third-party settles matcher -> matched=0, refunded=250.
	h.currentTime = endTime + 10
	settleData, _ := codec.PackSettleMatchingDonation(matcher)
	_, settleLogs := h.mustCall(caller, campaignAddr, settleData)

	var sawFullRefund bool
	for _, l := range settleLogs {
		if l.Address == campaignAddr {
			ev, err := codec.ParseCampaignLog(*l)
			if err != nil {
				t.Fatalf("ParseCampaignLog: %v", err)
			}
			if ev.Type == domain.CampaignEventMatchingSettled {
				if ev.MatchingDonor != matcher || ev.Matched.Int64() != 0 || ev.Refunded.Int64() != 250 {
					t.Fatalf("expected matched=0 refunded=250, got %+v", ev)
				}
				sawFullRefund = true
			}
		}
	}
	if !sawFullRefund {
		t.Fatal("expected MatchingDonationSettled event with full refund")
	}

	balMatcherCall, _ := contracts.PackBalanceOfERC20(matcher)
	balMatcherOut, _ := h.mustCall(caller, cgtAddr, balMatcherCall)
	balMatcher, _ := contracts.UnpackBalanceOfERC20(balMatcherOut)
	if balMatcher.Int64() != 250 {
		t.Fatalf("expected matcher full refund balance 250, got %s", balMatcher.String())
	}

	balBenCall, _ := contracts.PackBalanceOfERC20(beneficiary)
	balBenOut, _ := h.mustCall(caller, cgtAddr, balBenCall)
	balBen, _ := contracts.UnpackBalanceOfERC20(balBenOut)
	if balBen.Int64() != 0 {
		t.Fatalf("expected beneficiary balance 0, got %s", balBen.String())
	}
}
