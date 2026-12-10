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
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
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

func newReadPrimitiveMock(t *testing.T) *mockRPCCaller {
	t.Helper()
	deployedAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	senderAddr := common.HexToAddress("0x3333333333333333333333333333333333333333")
	topic0 := common.HexToHash("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	txHash := common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")

	return newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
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
}

func TestClient_ChainID(t *testing.T) {
	ctx := context.Background()
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

	chainID, err := client.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}
	if chainID.Cmp(big.NewInt(1337)) != 0 {
		t.Fatalf("ChainID = %s, want 1337", chainID)
	}
}

func TestClient_LatestBlockHeader(t *testing.T) {
	ctx := context.Background()
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

	header, err := client.LatestBlockHeader(ctx)
	if err != nil {
		t.Fatalf("LatestBlockHeader: %v", err)
	}
	if header.Number != 42 || header.Timestamp != 1701372800 {
		t.Fatalf("unexpected BlockHeader: %+v", header)
	}
}

func TestClient_EnsureContractDeployed(t *testing.T) {
	ctx := context.Background()
	deployedAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	emptyAddr := common.HexToAddress("0x2222222222222222222222222222222222222222")
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

	if err := client.EnsureContractDeployed(ctx, deployedAddr); err != nil {
		t.Fatalf("EnsureContractDeployed(deployed): %v", err)
	}
	if err := client.EnsureContractDeployed(ctx, emptyAddr); !errors.Is(err, domain.ErrContractNotFound) {
		t.Fatalf("EnsureContractDeployed(empty) err = %v, want ErrContractNotFound", err)
	}
}

func TestClient_PendingNonceAt(t *testing.T) {
	ctx := context.Background()
	senderAddr := common.HexToAddress("0x3333333333333333333333333333333333333333")
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

	nonce, err := client.PendingNonceAt(ctx, senderAddr)
	if err != nil {
		t.Fatalf("PendingNonceAt: %v", err)
	}
	if nonce != 7 {
		t.Fatalf("PendingNonceAt = %d, want 7", nonce)
	}
}

func TestClient_CallContract(t *testing.T) {
	ctx := context.Background()
	deployedAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

	out, err := client.CallContract(ctx, deployedAddr, []byte{0x01, 0x02, 0x03, 0x04})
	if err != nil {
		t.Fatalf("CallContract: %v", err)
	}
	if len(out) != 32 || common.BytesToAddress(out) != deployedAddr {
		t.Fatalf("unexpected CallContract output: %x", out)
	}
}

func TestClient_FilterLogs(t *testing.T) {
	ctx := context.Background()
	deployedAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	topic0 := common.HexToHash("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	txHash := common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	client := eth.NewClient(newReadPrimitiveMock(t), nil)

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

func TestRevertClassificationOnCallContract(t *testing.T) {
	ctx := context.Background()
	target := common.HexToAddress("0x4444444444444444444444444444444444444444")
	customErrPayload := hexutil.MustDecode("0xdeadc0de00000000000000000000000000000000000000000000000000000001")

	var callNum int
	mock := newMockRPCCaller(func(_ context.Context, method string, _ []any) (any, error) {
		if method != "eth_call" {
			return nil, fmt.Errorf("unexpected method %s", method)
		}
		callNum++
		if callNum == 1 {
			return nil, &mockRPCDataError{
				code: 3,
				msg:  "execution reverted",
				data: hexutil.Encode(customErrPayload),
			}
		}
		return nil, &mockRPCDataError{
			code: -32000,
			msg:  "Execution reverted",
			data: map[string]any{"data": hexutil.Encode(customErrPayload)},
		}
	})

	var decodedInput []byte
	client := eth.NewClient(mock, func(data []byte) error {
		decodedInput = bytes.Clone(data)
		return fmt.Errorf("%w: CampaignEnded()", domain.ErrExecutionReverted)
	})

	for i := range 2 {
		decodedInput = nil
		_, err := client.CallContract(ctx, target, []byte{0xaa})
		if !errors.Is(err, domain.ErrExecutionReverted) || !strings.Contains(err.Error(), "CampaignEnded()") {
			t.Fatalf("call %d revert err = %v, want ErrExecutionReverted with CampaignEnded()", i, err)
		}
		if !bytes.Equal(decodedInput, customErrPayload) {
			t.Fatalf("call %d decoder got %x, want %x", i, decodedInput, customErrPayload)
		}
	}
}

func TestGenerateAccount(t *testing.T) {
	addr, keyHex, err := eth.GenerateAccount()
	if err != nil {
		t.Fatalf("GenerateAccount: %v", err)
	}
	if addr == (common.Address{}) {
		t.Fatalf("expected non-zero address")
	}
	if len(keyHex) != 64 {
		t.Fatalf("private key hex length = %d, want 64", len(keyHex))
	}
	key, parsedAddr, err := eth.ParsePrivateKey(keyHex)
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}
	if parsedAddr != addr {
		t.Fatalf("parsed addr %s != generated addr %s", parsedAddr.Hex(), addr.Hex())
	}
	if key == nil {
		t.Fatalf("nil key")
	}
}

func decodeRawTx(t *testing.T, rawHex string) *types.Transaction {
	t.Helper()
	b, err := hexutil.Decode(rawHex)
	if err != nil {
		t.Fatalf("decode raw tx hex: %v", err)
	}
	tx := new(types.Transaction)
	if err := tx.UnmarshalBinary(b); err != nil {
		t.Fatalf("unmarshal raw tx: %v", err)
	}
	return tx
}

func TestTransact_SignsEIP155ZeroGasAndReleasesLockBeforePolling(t *testing.T) {
	ctx := context.Background()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	keyHex := hex.EncodeToString(crypto.FromECDSA(key))
	from := crypto.PubkeyToAddress(key.PublicKey)
	to := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")

	var (
		mu           sync.Mutex
		nonceCalls   int
		sendCalls    int
		receiptCalls int
		firstReceipt = make(chan struct{})
		releaseFirst = make(chan struct{})
	)
	mock := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil
		case "eth_getTransactionCount":
			mu.Lock()
			nonceCalls++
			n := nonceCalls - 1
			mu.Unlock()
			return hexutil.EncodeUint64(uint64(n)), nil
		case "eth_sendRawTransaction":
			mu.Lock()
			sendCalls++
			mu.Unlock()
			tx := decodeRawTx(t, args[0].(string))
			return tx.Hash().Hex(), nil
		case "eth_getTransactionReceipt":
			mu.Lock()
			receiptCalls++
			callNum := receiptCalls
			mu.Unlock()
			if callNum == 1 {
				close(firstReceipt)
				<-releaseFirst
			}
			txHash := args[0].(common.Hash)
			return map[string]any{
				"transactionHash": txHash.Hex(),
				"blockHash":       common.HexToHash("0x01").Hex(),
				"blockNumber":     "0x10",
				"gasUsed":         "0x5208",
				"status":          "0x1",
				"logs":            []any{},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	client := eth.NewClient(mock, nil)

	errCh1 := make(chan error, 1)
	go func() {
		_, err := client.Transact(ctx, keyHex, eth.TxRequest{
			To:   &to,
			Data: []byte{0x01},
		})
		errCh1 <- err
	}()

	<-firstReceipt

	errCh2 := make(chan error, 1)
	go func() {
		_, err := client.Transact(ctx, keyHex, eth.TxRequest{
			To:   &to,
			Data: []byte{0x02},
		})
		errCh2 <- err
	}()

	deadline := time.After(2 * time.Second)
	for {
		mu.Lock()
		sc := sendCalls
		mu.Unlock()
		if sc >= 2 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("second transaction did not send while first was polling; sendCalls=%d", sc)
		case <-time.After(10 * time.Millisecond):
		}
	}

	close(releaseFirst)

	if err := <-errCh1; err != nil {
		t.Fatalf("tx1: %v", err)
	}
	if err := <-errCh2; err != nil {
		t.Fatalf("tx2: %v", err)
	}

	calls := mock.Calls()
	var raws []string
	for _, c := range calls {
		if c.Method == "eth_sendRawTransaction" {
			raws = append(raws, c.Args[0].(string))
		}
	}
	if len(raws) != 2 {
		t.Fatalf("expected 2 raw tx sends, got %d", len(raws))
	}
	signer := types.NewEIP155Signer(big.NewInt(1337))
	for i, raw := range raws {
		tx := decodeRawTx(t, raw)
		sender, err := types.Sender(signer, tx)
		if err != nil {
			t.Fatalf("recover sender tx %d: %v", i, err)
		}
		if sender != from {
			t.Fatalf("tx %d sender = %s, want %s", i, sender.Hex(), from.Hex())
		}
		if tx.GasPrice().Sign() != 0 {
			t.Fatalf("tx %d gasPrice = %s, want 0", i, tx.GasPrice())
		}
		if tx.Gas() != 500_000 {
			t.Fatalf("tx %d gas = %d, want 500000", i, tx.Gas())
		}
		if tx.Nonce() != uint64(i) {
			t.Fatalf("tx %d nonce = %d, want %d", i, tx.Nonce(), i)
		}
		if tx.To() == nil || *tx.To() != to {
			t.Fatalf("tx %d to = %v, want %s", i, tx.To(), to.Hex())
		}
		wantData := []byte{byte(i + 1)}
		if !bytes.Equal(tx.Data(), wantData) {
			t.Fatalf("tx %d data = %x, want %x", i, tx.Data(), wantData)
		}
		if tx.ChainId().Cmp(big.NewInt(1337)) != 0 {
			t.Fatalf("tx %d chainId = %s, want 1337", i, tx.ChainId())
		}
	}
}

func TestWaitMined_RevertedReceiptClassifiesExecutionReverted(t *testing.T) {
	ctx := context.Background()
	txHash := common.HexToHash("0xdeadbeef")

	mock := newMockRPCCaller(func(_ context.Context, method string, _ []any) (any, error) {
		if method != "eth_getTransactionReceipt" {
			return nil, fmt.Errorf("unexpected method %s", method)
		}
		return map[string]any{
			"transactionHash": txHash.Hex(),
			"blockHash":       common.HexToHash("0x01").Hex(),
			"blockNumber":     "0x10",
			"status":          "0x0",
			"gasUsed":         "0x5208",
			"logs":            []any{},
		}, nil
	})

	client := eth.NewClient(mock, nil)
	receipt, err := client.WaitMined(ctx, txHash)
	if receipt == nil {
		t.Fatalf("expected receipt")
	}
	if !errors.Is(err, domain.ErrExecutionReverted) {
		t.Fatalf("err = %v, want ErrExecutionReverted", err)
	}
}

func TestBuildTokenCallTxs_InsufficientAllowanceReturnsApproveThenCall(t *testing.T) {
	ctx := context.Background()
	from := common.HexToAddress("0x1111111111111111111111111111111111111111")
	token := common.HexToAddress("0x2222222222222222222222222222222222222222")
	target := common.HexToAddress("0x3333333333333333333333333333333333333333")
	amount := big.NewInt(1000)
	callData := []byte{0xde, 0xad, 0xbe, 0xef}

	mock := newMockRPCCaller(func(_ context.Context, method string, _ []any) (any, error) {
		switch method {
		case "eth_getCode":
			return "0x6000", nil
		case "eth_chainId":
			return "0x539", nil
		case "eth_getTransactionCount":
			return "0x7", nil
		case "eth_call":
			return "0x" + common.Bytes2Hex(common.LeftPadBytes(big.NewInt(100).Bytes(), 32)), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	client := eth.NewClient(mock, nil)
	txs, err := client.BuildTokenCallTxs(ctx, eth.TokenCallTxParams{
		From:             from,
		TokenAddress:     token,
		SpenderAndTarget: target,
		Amount:           amount,
		CallData:         callData,
		CallDescription:  "donate",
	})
	if err != nil {
		t.Fatalf("BuildTokenCallTxs: %v", err)
	}
	if len(txs) != 2 {
		t.Fatalf("len(txs) = %d, want 2", len(txs))
	}
	if txs[0].To != token || txs[0].Nonce != 7 || txs[0].GasLimit != 100_000 {
		t.Fatalf("unexpected tx0: %+v", txs[0])
	}
	if txs[0].GasPrice.Sign() != 0 || txs[0].Value.Sign() != 0 {
		t.Fatalf("tx0 gasPrice/value not zero")
	}
	if txs[0].ChainID.Cmp(big.NewInt(1337)) != 0 {
		t.Fatalf("tx0 chainId=%s", txs[0].ChainID)
	}
	wantApprove := append([]byte{0x09, 0x5e, 0xa7, 0xb3}, common.LeftPadBytes(target.Bytes(), 32)...)
	wantApprove = append(wantApprove, common.LeftPadBytes(amount.Bytes(), 32)...)
	if !bytes.Equal(txs[0].Data, wantApprove) {
		t.Fatalf("tx0 data = %x, want %x", txs[0].Data, wantApprove)
	}
	if txs[1].To != target || txs[1].Nonce != 8 || txs[1].GasLimit != 250_000 {
		t.Fatalf("unexpected tx1: %+v", txs[1])
	}
	if !bytes.Equal(txs[1].Data, callData) {
		t.Fatalf("tx1 calldata mismatch")
	}
}

func TestBuildTokenCallTxs_SufficientAllowanceReturnsSingleCall(t *testing.T) {
	ctx := context.Background()
	from := common.HexToAddress("0x1111111111111111111111111111111111111111")
	token := common.HexToAddress("0x2222222222222222222222222222222222222222")
	target := common.HexToAddress("0x3333333333333333333333333333333333333333")
	amount := big.NewInt(1000)
	callData := []byte{0xca, 0xfe}

	mock := newMockRPCCaller(func(_ context.Context, method string, _ []any) (any, error) {
		switch method {
		case "eth_getCode":
			return "0x6000", nil
		case "eth_chainId":
			return "0x539", nil
		case "eth_getTransactionCount":
			return "0x9", nil
		case "eth_call":
			return "0x" + common.Bytes2Hex(common.LeftPadBytes(big.NewInt(5000).Bytes(), 32)), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	client := eth.NewClient(mock, nil)
	txs, err := client.BuildTokenCallTxs(ctx, eth.TokenCallTxParams{
		From:             from,
		TokenAddress:     token,
		SpenderAndTarget: target,
		Amount:           amount,
		CallData:         callData,
		CallDescription:  "registerMatchingDonor",
	})
	if err != nil {
		t.Fatalf("BuildTokenCallTxs: %v", err)
	}
	if len(txs) != 1 {
		t.Fatalf("len(txs) = %d, want 1", len(txs))
	}
	tx := txs[0]
	if tx.To != target || tx.Nonce != 9 || tx.GasLimit != 250_000 {
		t.Fatalf("unexpected tx: %+v", tx)
	}
	if tx.GasPrice.Sign() != 0 || tx.Value.Sign() != 0 {
		t.Fatalf("gasPrice/value not zero")
	}
	if !bytes.Equal(tx.Data, callData) {
		t.Fatalf("calldata mismatch")
	}
}

func TestBuildTokenCallTxs_ContractNotFound(t *testing.T) {
	ctx := context.Background()
	from := common.HexToAddress("0x1111111111111111111111111111111111111111")
	token := common.HexToAddress("0x2222222222222222222222222222222222222222")
	target := common.HexToAddress("0x3333333333333333333333333333333333333333")
	mock := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_getCode":
			addr := args[0].(common.Address)
			if addr == token {
				return "0x", nil
			}
			return "0x6000", nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})
	client := eth.NewClient(mock, nil)
	_, err := client.BuildTokenCallTxs(ctx, eth.TokenCallTxParams{
		From: from, TokenAddress: token, SpenderAndTarget: target,
		Amount: big.NewInt(1), CallData: []byte{0x01}, CallDescription: "x",
	})
	if !errors.Is(err, domain.ErrContractNotFound) {
		t.Fatalf("err = %v, want ErrContractNotFound", err)
	}
}
