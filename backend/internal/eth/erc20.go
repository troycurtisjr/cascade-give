package eth

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// TokenCallTxParams describes an ERC-20-gated contract call for which the
// client should build an unsigned transaction sequence.
type TokenCallTxParams struct {
	From             common.Address
	TokenAddress     common.Address
	SpenderAndTarget common.Address
	Amount           *big.Int
	CallData         []byte
	CallDescription  string
}

func (c *Client) erc20Allowance(ctx context.Context, token, owner, spender common.Address) (*big.Int, error) {
	data, err := contracts.PackAllowanceERC20(owner, spender)
	if err != nil {
		return nil, fmt.Errorf("erc20 allowance(%s,%s): %w", owner.Hex(), spender.Hex(), err)
	}
	out, err := c.CallContract(ctx, token, data)
	if err != nil {
		return nil, fmt.Errorf("erc20 allowance(%s,%s): %w", owner.Hex(), spender.Hex(), err)
	}
	return contracts.UnpackAllowanceERC20(out)
}

func newUnsignedTx(from, to common.Address, nonce, gasLimit uint64, data []byte, chainID *big.Int, desc string) domain.UnsignedTx {
	return domain.UnsignedTx{
		From:        from,
		To:          to,
		Nonce:       nonce,
		GasLimit:    gasLimit,
		GasPrice:    new(big.Int),
		Value:       new(big.Int),
		Data:        data,
		ChainID:     chainID,
		Description: desc,
	}
}

// BuildTokenCallTxs builds the unsigned transaction sequence for an ERC-20-gated
// contract call. It checks allowance(from, spenderAndTarget) and returns either
// [approve, call] when allowance is insufficient or [call] when sufficient.
func (c *Client) BuildTokenCallTxs(ctx context.Context, params TokenCallTxParams) ([]domain.UnsignedTx, error) {
	if params.From == (common.Address{}) {
		return nil, fmt.Errorf("%w: from address is required", domain.ErrValidation)
	}
	if params.TokenAddress == (common.Address{}) {
		return nil, fmt.Errorf("%w: token address is required", domain.ErrValidation)
	}
	if params.SpenderAndTarget == (common.Address{}) {
		return nil, fmt.Errorf("%w: spender/target address is required", domain.ErrValidation)
	}
	if params.Amount == nil || params.Amount.Sign() <= 0 {
		return nil, fmt.Errorf("%w: amount must be a positive integer", domain.ErrValidation)
	}
	if len(params.CallData) == 0 {
		return nil, fmt.Errorf("%w: call data is required", domain.ErrValidation)
	}

	if err := c.EnsureContractDeployed(ctx, params.TokenAddress); err != nil {
		return nil, fmt.Errorf("token contract: %w", err)
	}
	if err := c.EnsureContractDeployed(ctx, params.SpenderAndTarget); err != nil {
		return nil, fmt.Errorf("target contract: %w", err)
	}

	chainID, err := c.ChainID(ctx)
	if err != nil {
		return nil, err
	}
	nonce, err := c.PendingNonceAt(ctx, params.From)
	if err != nil {
		return nil, err
	}
	allowance, err := c.erc20Allowance(ctx, params.TokenAddress, params.From, params.SpenderAndTarget)
	if err != nil {
		return nil, err
	}

	desc := strings.TrimSpace(params.CallDescription)
	if desc == "" {
		desc = "contract call"
	}

	if allowance.Cmp(params.Amount) >= 0 {
		return []domain.UnsignedTx{
			newUnsignedTx(params.From, params.SpenderAndTarget, nonce, tokenCallGasLimit, params.CallData, chainID, desc),
		}, nil
	}

	approveData, err := contracts.PackApproveERC20(params.SpenderAndTarget, params.Amount)
	if err != nil {
		return nil, err
	}
	approveDesc := fmt.Sprintf("Approve %s to spend tokens for %s", params.SpenderAndTarget.Hex(), desc)
	return []domain.UnsignedTx{
		newUnsignedTx(params.From, params.TokenAddress, nonce, approveGasLimit, approveData, chainID, approveDesc),
		newUnsignedTx(params.From, params.SpenderAndTarget, nonce+1, tokenCallGasLimit, params.CallData, chainID, desc),
	}, nil
}
