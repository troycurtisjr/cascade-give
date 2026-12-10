package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < 2 {
		fmt.Println("usage: cgt-setup <private key> [dst mint addr...]")
		os.Exit(1)
	}

	privKeyHex := os.Args[1]
	_, _, err := eth.ParsePrivateKey(privKeyHex)

	if err != nil {
		fmt.Printf("Failed to parse private key: %v\n", err)
		os.Exit(1)
	}

	rpcURL := getEnv("ETH_RPC_URL", "http://localhost:8545")

	fmt.Printf("Using RPC URL: %s\n", rpcURL)

	tokenContract, err := contracts.PackDeployCGT()
	if err != nil {
		fmt.Printf("Failed to pack token contract: %v\n", err)
		os.Exit(1)
	}

	// Connect to the Ethereum JSON-RPC endpoint.
	client, err := eth.Dial(ctx, rpcURL)
	if err != nil {
		fmt.Printf("connect ethereum rpc %v\n", err)
		os.Exit(1)
	}
	defer client.Close()

	receipt, err := client.DeployContract(ctx, privKeyHex, tokenContract)

	fmt.Printf("Deployed CGT contract to %v in block %v\n",
		receipt.ContractAddress, receipt.BlockNumber)

	cgtAllocation, _ := db.ParseBigInt("1000000000")
	for i := 2; i < len(os.Args); i++ {
		addr, err := db.ParseAddress(os.Args[i])
		if err != nil {
			fmt.Printf("error parsing address %v: %v\n", os.Args[i], err)
			os.Exit(1)
		}
		mint, err := contracts.PackMintCGT(addr, cgtAllocation)
		if err != nil {
			fmt.Printf("error packing mint call for %v: %v\n", addr, err)
			os.Exit(1)
		}
		_, err = client.Transact(ctx, privKeyHex, eth.TxRequest{
			To: &receipt.ContractAddress, Data: mint,
		})
		if err != nil {
			fmt.Printf("error calling mint on CGT: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Minted %s to address %s\n", cgtAllocation, addr)
	}
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}
