package eth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

type rpcHandlerFunc func(ctx context.Context, method string, args []any) (any, error)

type mockRPCCaller struct {
	mu      sync.Mutex
	calls   []recordedCall
	handler rpcHandlerFunc
}

type recordedCall struct {
	Method string
	Args   []any
}

func newMockRPCCaller(handler rpcHandlerFunc) *mockRPCCaller {
	return &mockRPCCaller{handler: handler}
}

func (m *mockRPCCaller) CallContext(ctx context.Context, result any, method string, args ...any) error {
	m.mu.Lock()
	m.calls = append(m.calls, recordedCall{Method: method, Args: args})
	m.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	resp, err := m.handler(ctx, method, args)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal mock response for %s: %w", method, err)
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return fmt.Errorf("unmarshal mock response for %s (%s): %w", method, string(raw), err)
	}
	return nil
}

func (m *mockRPCCaller) Calls() []recordedCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedCall, len(m.calls))
	copy(out, m.calls)
	return out
}

type mockRPCDataError struct {
	code int
	msg  string
	data any
}

var (
	_ rpc.Error     = (*mockRPCDataError)(nil)
	_ rpc.DataError = (*mockRPCDataError)(nil)
)

func (e *mockRPCDataError) Error() string  { return e.msg }
func (e *mockRPCDataError) ErrorCode() int { return e.code }
func (e *mockRPCDataError) ErrorData() any { return e.data }

func TestReadPrimitives(t *testing.T) {
	ctx := context.Background()
	deployedAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	emptyAddr := common.HexToAddress("0x2222222222222222222222222222222222222222")
	senderAddr := common.HexToAddress("0x3333333333333333333333333333333333333333")
	topic0 := common.HexToHash("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	txHash := common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

	mock := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil // 1337
		case "eth_getBlockByNumber":
			if len(args) != 2 || args[0] != "latest" || args[1] != false {
				return nil, fmt.Errorf("unexpected eth_getBlockByNumber args: %#v", args)
			}
			return map[string]any{
				"number":    "0x2a",       // 42
				"timestamp": "0x6568e380", // 1701372800
				"hash":      "0xcccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
			}, nil
		case "eth_getCode":
			addr, _ := args[0].(common.Address)
			if addr == deployedAddr {
				return "0x6080604052", nil
			}
			return "0x", nil
		case "eth_getTransactionCount":
			addr, _ := args[0].(common.Address)
			if addr == senderAddr && args[1] == "pending" {
				return "0x7", nil
			}
			return "0x0", nil
		case "eth_estimateGas":
			return "0x15f90", nil // 90000
		case "eth_call":
			return "0x0000000000000000000000001111111111111111111111111111111111111111", nil
		case "eth_getLogs":
			return []map[string]any{
				{
					"address":          deployedAddr.Hex(),
					"topics":           []string{topic0.Hex()},
					"data":             "0x0000000000000000000000000000000000000000000000000000000000000064",
					"blockNumber":      "0xa",
					"transactionHash":  txHash.Hex(),
					"transactionIndex": "0x1",
					"logIndex":         "0x2",
					"removed":          false,
				},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC method: %s", method)
		}
	})

	client := eth.NewClient(mock)

	chainID, err := client.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}
	if chainID.Cmp(big.NewInt(1337)) != 0 {
		t.Fatalf("ChainID = %s, want 1337", chainID)
	}

	header, err := client.LatestBlockHeader(ctx)
	if err != nil {
		t.Fatalf("LatestBlockHeader: %v", err)
	}
	if header.Number != 42 || header.Timestamp != 1701372800 {
		t.Fatalf("unexpected BlockHeader: %+v", header)
	}
	if !header.Time().Equal(time.Unix(1701372800, 0).UTC()) {
		t.Fatalf("unexpected header.Time(): %v", header.Time())
	}

	if err := client.EnsureContractDeployed(ctx, deployedAddr); err != nil {
		t.Fatalf("EnsureContractDeployed(deployed): %v", err)
	}
	if err := client.EnsureContractDeployed(ctx, emptyAddr); !errors.Is(err, domain.ErrContractNotFound) {
		t.Fatalf("EnsureContractDeployed(empty) err = %v, want ErrContractNotFound", err)
	}

	nonce, err := client.PendingNonceAt(ctx, senderAddr)
	if err != nil {
		t.Fatalf("PendingNonceAt: %v", err)
	}
	if nonce != 7 {
		t.Fatalf("PendingNonceAt = %d, want 7", nonce)
	}

	gas, err := client.EstimateGas(ctx, eth.CallMsg{
		From: senderAddr,
		To:   &deployedAddr,
		Data: []byte{0xde, 0xad, 0xbe, 0xef},
	})
	if err != nil {
		t.Fatalf("EstimateGas: %v", err)
	}
	if gas != 90_000 {
		t.Fatalf("EstimateGas = %d, want 90000", gas)
	}

	out, err := client.CallContract(ctx, deployedAddr, []byte{0x01, 0x02, 0x03, 0x04})
	if err != nil {
		t.Fatalf("CallContract: %v", err)
	}
	if len(out) != 32 || common.BytesToAddress(out) != deployedAddr {
		t.Fatalf("unexpected CallContract output: %x", out)
	}

	logs, err := client.FilterLogs(ctx, []common.Address{deployedAddr}, 5, 15, [][]common.Hash{{topic0}})
	if err != nil {
		t.Fatalf("FilterLogs: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("len(logs) = %d, want 1", len(logs))
	}
	if logs[0].Address != deployedAddr || logs[0].BlockNumber != 10 || logs[0].Index != 2 || logs[0].TxHash != txHash {
		t.Fatalf("unexpected parsed log: %+v", logs[0])
	}
}

func TestRevertClassificationOnEstimateGasAndCallContract(t *testing.T) {
	ctx := context.Background()
	target := common.HexToAddress("0x4444444444444444444444444444444444444444")
	customErrPayload := hexutil.MustDecode("0xdeadc0de00000000000000000000000000000000000000000000000000000001")

	mock := newMockRPCCaller(func(_ context.Context, method string, _ []any) (any, error) {
		switch method {
		case "eth_estimateGas":
			return nil, &mockRPCDataError{
				code: 3,
				msg:  "execution reverted",
				data: hexutil.Encode(customErrPayload),
			}
		case "eth_call":
			// Besu-style -32000 nested error data
			return nil, &mockRPCDataError{
				code: -32000,
				msg:  "Execution reverted",
				data: map[string]any{"data": hexutil.Encode(customErrPayload)},
			}
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	var decodedInput []byte
	client := eth.NewClient(mock, eth.WithRevertDecoder(func(data []byte) error {
		decodedInput = bytes.Clone(data)
		return fmt.Errorf("%w: CampaignEnded()", domain.ErrExecutionReverted)
	}))

	_, err := client.EstimateGas(ctx, eth.CallMsg{To: &target, Data: []byte{0xaa}})
	if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "CampaignEnded()") {
		t.Fatalf("EstimateGas revert err = %v, want ErrExecutionReverted with CampaignEnded()", err)
	}
	if !bytes.Equal(decodedInput, customErrPayload) {
		t.Fatalf("decoder got %x, want %x", decodedInput, customErrPayload)
	}

	decodedInput = nil
	_, err = client.CallContract(ctx, target, []byte{0xbb})
	if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "CampaignEnded()") {
		t.Fatalf("CallContract revert err = %v, want ErrExecutionReverted with CampaignEnded()", err)
	}
	if !bytes.Equal(decodedInput, customErrPayload) {
		t.Fatalf("decoder got %x, want %x", decodedInput, customErrPayload)
	}
}
