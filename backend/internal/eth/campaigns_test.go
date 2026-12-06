package eth_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

type campaignMockRPC struct {
	codeHex        string
	callOutHex     string
	estimateGasErr error
	receiptFn      func(tx *types.Transaction) (any, error)
	decodedTx      *types.Transaction
}

func (m *campaignMockRPC) CallContext(ctx context.Context, result any, method string, args ...any) error {
	assign := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, result)
	}

	switch method {
	case "eth_chainId":
		return assign("0x539")
	case "eth_getTransactionCount":
		return assign("0x1")
	case "eth_gasPrice":
		return assign("0x0")
	case "eth_getCode":
		return assign(m.codeHex)
	case "eth_call":
		return assign(m.callOutHex)
	case "eth_estimateGas":
		if m.estimateGasErr != nil {
			return m.estimateGasErr
		}
		return assign("0x50000")
	case "eth_sendRawTransaction":
		rawHex := args[0].(string)
		rawBytes, err := hex.DecodeString(strings.TrimPrefix(rawHex, "0x"))
		if err != nil {
			return err
		}
		var tx types.Transaction
		if err := rlp.DecodeBytes(rawBytes, &tx); err != nil {
			return err
		}
		m.decodedTx = &tx
		return assign(tx.Hash().Hex())
	case "eth_getTransactionReceipt":
		resp, err := m.receiptFn(m.decodedTx)
		if err != nil {
			return err
		}
		return assign(resp)
	default:
		return fmt.Errorf("unexpected method %q", method)
	}
}

type mockDataError struct {
	msg  string
	code int
	data any
}

func (e mockDataError) Error() string  { return e.msg }
func (e mockDataError) ErrorCode() int { return e.code }
func (e mockDataError) ErrorData() any { return e.data }

func TestService_CampaignOperations(t *testing.T) {
	ks, err := eth.NewKeyStoreFromMnemonic(eth.DefaultDevMnemonic, 3)
	if err != nil {
		t.Fatalf("keystore: %v", err)
	}

	creator := common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	destination := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	donor := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC")
	campaignAddr := common.HexToAddress("0x5FbDB2315678afecb367f032d93F642f64180aa3")

	campaignABI := contracts.MatchingDonationCampaignABI()

	t.Run("DeployCampaign sends contract creation tx and returns contractAddress", func(t *testing.T) {
		rpcMock := &campaignMockRPC{
			receiptFn: func(tx *types.Transaction) (any, error) {
				return map[string]any{
					"transactionHash": tx.Hash().Hex(),
					"contractAddress": campaignAddr.Hex(),
					"blockNumber":     "0xa",
					"gasUsed":         "0x493e0",
					"status":          "0x1",
				}, nil
			},
		}

		svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))
		res, err := svc.DeployCampaign(context.Background(), eth.DeployCampaignRequest{
			From:            creator,
			Destination:     destination,
			DurationSeconds: 3600,
		})
		if err != nil {
			t.Fatalf("DeployCampaign failed: %v", err)
		}

		if rpcMock.decodedTx.To() != nil {
			t.Fatalf("expected To == nil for contract creation, got %v", rpcMock.decodedTx.To())
		}
		expectedDeploy, _ := contracts.PackDeployMatchingDonationCampaign(destination, 3600)
		if !bytes.Equal(rpcMock.decodedTx.Data(), expectedDeploy) {
			t.Fatal("deployed tx data does not match expected creation bytecode + constructor args")
		}
		if res.ContractAddress != campaignAddr {
			t.Errorf("expected contractAddress %s, got %s", campaignAddr.Hex(), res.ContractAddress.Hex())
		}
		if res.DurationSeconds != 3600 {
			t.Errorf("expected durationSeconds 3600, got %d", res.DurationSeconds)
		}
	})

	t.Run("DonateToCampaign sends empty calldata value transfer to trigger receive()", func(t *testing.T) {
		donation := big.NewInt(500_000_000_000_000_000)
		rpcMock := &campaignMockRPC{
			codeHex: "0x60806040",
			receiptFn: func(tx *types.Transaction) (any, error) {
				return map[string]any{
					"transactionHash": tx.Hash().Hex(),
					"blockNumber":     "0xb",
					"gasUsed":         "0xafc8",
					"status":          "0x1",
				}, nil
			},
		}

		svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))
		res, err := svc.DonateToCampaign(context.Background(), eth.DonateCampaignRequest{
			From:     donor,
			Campaign: campaignAddr,
			Value:    donation,
		})
		if err != nil {
			t.Fatalf("DonateToCampaign failed: %v", err)
		}

		if len(rpcMock.decodedTx.Data()) != 0 {
			t.Errorf("expected empty calldata for receive(), got %x", rpcMock.decodedTx.Data())
		}
		if rpcMock.decodedTx.Value().Cmp(donation) != 0 {
			t.Errorf("expected tx value %s, got %s", donation, rpcMock.decodedTx.Value())
		}
		if res.Campaign != campaignAddr || res.Value.Cmp(donation) != 0 {
			t.Errorf("unexpected DonateToCampaign result: %+v", res)
		}
	})

	t.Run("EndCampaign parses CampaignEnded payout event and decodes revert errors", func(t *testing.T) {
		payout := big.NewInt(1_500_000_000_000_000_000)
		logData, err := campaignABI.Events["CampaignEnded"].Inputs.NonIndexed().Pack(payout)
		if err != nil {
			t.Fatalf("pack CampaignEnded data: %v", err)
		}

		rpcMock := &campaignMockRPC{
			codeHex: "0x60806040",
			receiptFn: func(tx *types.Transaction) (any, error) {
				return map[string]any{
					"transactionHash": tx.Hash().Hex(),
					"blockNumber":     "0xc",
					"gasUsed":         "0x9c40",
					"status":          "0x1",
					"logs": []map[string]any{
						{
							"address": campaignAddr.Hex(),
							"topics": []string{
								campaignABI.Events["CampaignEnded"].ID.Hex(),
								common.BytesToHash(creator.Bytes()).Hex(),
								common.BytesToHash(destination.Bytes()).Hex(),
							},
							"data": hexutil.Encode(logData),
						},
					},
				}, nil
			},
		}

		svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))
		res, err := svc.EndCampaign(context.Background(), eth.EndCampaignRequest{
			From:     creator,
			Campaign: campaignAddr,
		})
		if err != nil {
			t.Fatalf("EndCampaign failed: %v", err)
		}
		if res.Destination != destination || res.AmountTransferred.Cmp(payout) != 0 {
			t.Errorf("unexpected EndCampaign result: %+v", res)
		}

		// Verify revert error decoding during eth_estimateGas.
		errSelector := campaignABI.Errors["CampaignAlreadyEnded"].ID.Bytes()[:4]
		rpcMock.estimateGasErr = mockDataError{
			msg:  "execution reverted",
			code: 3,
			data: hexutil.Encode(errSelector),
		}
		_, err = svc.EndCampaign(context.Background(), eth.EndCampaignRequest{
			From:     creator,
			Campaign: campaignAddr,
		})
		if !errors.Is(err, eth.ErrExecutionReverted) {
			t.Fatalf("expected ErrExecutionReverted, got %v", err)
		}
		if !strings.Contains(err.Error(), "CampaignAlreadyEnded") {
			t.Errorf("expected decoded CampaignAlreadyEnded in error, got %q", err.Error())
		}
	})

	t.Run("GetCampaign unpacks getStatus and returns ErrContractNotFound when code is empty", func(t *testing.T) {
		outBytes, err := campaignABI.Methods["getStatus"].Outputs.Pack(
			creator,
			destination,
			big.NewInt(1_700_003_600),
			big.NewInt(2_000),
			false,
		)
		if err != nil {
			t.Fatalf("pack getStatus output: %v", err)
		}

		rpcMock := &campaignMockRPC{
			codeHex:    "0x60806040",
			callOutHex: hexutil.Encode(outBytes),
		}
		svc := eth.NewService(rpcMock, ks)

		status, err := svc.GetCampaign(context.Background(), campaignAddr)
		if err != nil {
			t.Fatalf("GetCampaign failed: %v", err)
		}
		if status.Creator != creator || status.Destination != destination || status.Deadline != 1_700_003_600 {
			t.Errorf("unexpected status metadata: %+v", status)
		}
		if status.Balance.Uint64() != 2_000 || status.Ended {
			t.Errorf("unexpected status balance/ended: %+v", status)
		}

		rpcMock.codeHex = "0x"
		_, err = svc.GetCampaign(context.Background(), campaignAddr)
		if !errors.Is(err, eth.ErrContractNotFound) {
			t.Fatalf("expected ErrContractNotFound on empty code, got %v", err)
		}
	})
}
