package eth_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

type mockRPCCaller struct {
	chainIDHex       string
	nonceHex         string
	gasPriceHex      string
	gasLimitHex      string
	sendErr          error
	receiptFn        func(ctx context.Context, txHashHex string) (any, error)
	rawSubmittedTx   string
	decodedTx        *types.Transaction
	chainIDCallCount atomic.Int32
}

func (m *mockRPCCaller) CallContext(ctx context.Context, result any, method string, args ...any) error {
	assignJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, result)
	}

	switch method {
	case "eth_chainId":
		m.chainIDCallCount.Add(1)
		return assignJSON(m.chainIDHex)
	case "eth_getTransactionCount":
		return assignJSON(m.nonceHex)
	case "eth_gasPrice":
		return assignJSON(m.gasPriceHex)
	case "eth_estimateGas":
		return assignJSON(m.gasLimitHex)
	case "eth_sendRawTransaction":
		if m.sendErr != nil {
			return m.sendErr
		}
		if len(args) != 1 {
			return fmt.Errorf("expected 1 arg for eth_sendRawTransaction, got %d", len(args))
		}
		rawHex, ok := args[0].(string)
		if !ok {
			return fmt.Errorf("expected string arg, got %T", args[0])
		}
		m.rawSubmittedTx = rawHex

		rawBytes, err := hex.DecodeString(strings.TrimPrefix(rawHex, "0x"))
		if err != nil {
			return fmt.Errorf("invalid hex payload: %w", err)
		}
		var tx types.Transaction
		if err := rlp.DecodeBytes(rawBytes, &tx); err != nil {
			return fmt.Errorf("failed to RLP decode raw tx: %w", err)
		}
		m.decodedTx = &tx
		return assignJSON(tx.Hash().Hex())
	case "eth_getTransactionReceipt":
		txHashHex := args[0].(string)
		resp, err := m.receiptFn(ctx, txHashHex)
		if err != nil {
			return err
		}
		return assignJSON(resp)
	default:
		return fmt.Errorf("unexpected RPC method %q", method)
	}
}

func TestService_Transfer_RLPAndEIP155Verification(t *testing.T) {
	ks, err := eth.NewKeyStoreFromMnemonic(eth.DefaultDevMnemonic, 2)
	if err != nil {
		t.Fatalf("failed to create keystore: %v", err)
	}

	from := common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	to := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")
	amount := big.NewInt(1_000_000_000_000_000_000)

	var receiptPolls atomic.Int32
	rpcMock := &mockRPCCaller{
		chainIDHex:  "0x539",  // 1337
		nonceHex:    "0x7",    // 7
		gasPriceHex: "0x0",    // 0
		gasLimitHex: "0x5208", // 21000
		receiptFn: func(ctx context.Context, txHashHex string) (any, error) {
			if receiptPolls.Add(1) < 2 {
				return nil, nil // JSON null when pending
			}
			return map[string]any{
				"transactionHash": txHashHex,
				"blockNumber":     "0x2a",   // 42
				"gasUsed":         "0x5208", // 21000
				"status":          "0x1",
			}, nil
		},
	}

	svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))

	res, err := svc.Transfer(context.Background(), eth.TransferRequest{
		From:  from,
		To:    to,
		Value: amount,
	})
	if err != nil {
		t.Fatalf("unexpected Transfer error: %v", err)
	}

	if !strings.HasPrefix(rpcMock.rawSubmittedTx, "0x") {
		t.Errorf("expected 0x-prefixed raw tx hex, got %q", rpcMock.rawSubmittedTx)
	}
	if rpcMock.decodedTx == nil {
		t.Fatal("expected RLP-decoded transaction from eth_sendRawTransaction")
	}

	signer := types.NewEIP155Signer(big.NewInt(1337))
	recoveredSender, err := types.Sender(signer, rpcMock.decodedTx)
	if err != nil {
		t.Fatalf("failed to recover EIP-155 sender from RLP tx: %v", err)
	}
	if recoveredSender != from {
		t.Errorf("expected signer %s, got %s", from.Hex(), recoveredSender.Hex())
	}
	if rpcMock.decodedTx.Nonce() != 7 {
		t.Errorf("expected nonce 7, got %d", rpcMock.decodedTx.Nonce())
	}
	if *rpcMock.decodedTx.To() != to {
		t.Errorf("expected recipient %s, got %s", to.Hex(), rpcMock.decodedTx.To().Hex())
	}
	if rpcMock.decodedTx.Value().Cmp(amount) != 0 {
		t.Errorf("expected value %s, got %s", amount, rpcMock.decodedTx.Value())
	}

	if res.TransactionHash != rpcMock.decodedTx.Hash() {
		t.Errorf("expected hash %s, got %s", rpcMock.decodedTx.Hash().Hex(), res.TransactionHash.Hex())
	}
	if res.BlockNumber != 42 {
		t.Errorf("expected block 42, got %d", res.BlockNumber)
	}
	if res.GasUsed != 21000 {
		t.Errorf("expected gasUsed 21000, got %d", res.GasUsed)
	}

	// Second call should reuse cached chain ID.
	if _, err := svc.Transfer(context.Background(), eth.TransferRequest{From: from, To: to, Value: amount}); err != nil {
		t.Fatalf("second Transfer failed: %v", err)
	}
	if got := rpcMock.chainIDCallCount.Load(); got != 1 {
		t.Errorf("expected eth_chainId to be queried once and cached, got %d calls", got)
	}
}

func TestService_Transfer_ErrorCases(t *testing.T) {
	ks, err := eth.NewKeyStoreFromMnemonic(eth.DefaultDevMnemonic, 2)
	if err != nil {
		t.Fatalf("failed to create keystore: %v", err)
	}

	from := common.HexToAddress("0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266")
	to := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8")

	t.Run("unknown source account", func(t *testing.T) {
		svc := eth.NewService(&mockRPCCaller{}, ks)
		_, err := svc.Transfer(context.Background(), eth.TransferRequest{
			From:  common.HexToAddress("0x000000000000000000000000000000000000dEaD"),
			To:    to,
			Value: big.NewInt(100),
		})
		if !errors.Is(err, eth.ErrUnknownAccount) {
			t.Fatalf("expected ErrUnknownAccount, got %v", err)
		}
	})

	t.Run("reverted receipt", func(t *testing.T) {
		rpcMock := &mockRPCCaller{
			chainIDHex:  "0x539",
			nonceHex:    "0x0",
			gasPriceHex: "0x0",
			gasLimitHex: "0x5208",
			receiptFn: func(ctx context.Context, txHashHex string) (any, error) {
				return map[string]any{
					"transactionHash": txHashHex,
					"blockNumber":     "0x1",
					"gasUsed":         "0x5208",
					"status":          "0x0",
				}, nil
			},
		}
		svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))
		_, err := svc.Transfer(context.Background(), eth.TransferRequest{
			From:  from,
			To:    to,
			Value: big.NewInt(100),
		})
		if !errors.Is(err, eth.ErrTransactionReverted) {
			t.Fatalf("expected ErrTransactionReverted, got %v", err)
		}
	})

	t.Run("context timeout waiting for receipt", func(t *testing.T) {
		rpcMock := &mockRPCCaller{
			chainIDHex:  "0x539",
			nonceHex:    "0x0",
			gasPriceHex: "0x0",
			gasLimitHex: "0x5208",
			receiptFn: func(ctx context.Context, txHashHex string) (any, error) {
				return nil, nil
			},
		}
		svc := eth.NewService(rpcMock, ks, eth.WithPollInterval(5*time.Millisecond))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()

		_, err := svc.Transfer(ctx, eth.TransferRequest{
			From:  from,
			To:    to,
			Value: big.NewInt(100),
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
	})
}
