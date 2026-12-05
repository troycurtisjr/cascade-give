package eth

import (
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// DefaultDevMnemonic is the standard Hardhat/Anvil BIP-39 development mnemonic.
const DefaultDevMnemonic = "test test test test test test test test test test test junk"

// DefaultDevAccountCount is the default number of derived development accounts.
const DefaultDevAccountCount = 10

const hardenedOffset uint32 = 0x80000000

// ErrUnknownAccount indicates that the requested source address is not managed by the keystore.
var ErrUnknownAccount = errors.New("unknown source account")

type accountEntry struct {
	privateKey *ecdsa.PrivateKey
	mu         sync.Mutex
}

// KeyStore manages derived ECDSA private keys and per-account transaction serialization locks.
type KeyStore struct {
	accounts map[common.Address]*accountEntry
}

// NewKeyStoreFromMnemonic derives count Ethereum accounts from a BIP-39 mnemonic
// along the standard BIP-44 path m/44'/60'/0'/0/{0..count-1}.
func NewKeyStoreFromMnemonic(mnemonic string, count int) (*KeyStore, error) {
	normalized := strings.Join(strings.Fields(mnemonic), " ")
	if normalized == "" {
		return nil, errors.New("mnemonic must not be empty")
	}
	if count <= 0 {
		return nil, errors.New("account count must be positive")
	}

	seed, err := pbkdf2.Key(sha512.New, normalized, []byte("mnemonic"), 2048, 64)
	if err != nil {
		return nil, fmt.Errorf("derive bip39 seed: %w", err)
	}

	masterKey, masterChainCode, err := masterKeyFromSeed(seed)
	if err != nil {
		return nil, err
	}

	// Derive m/44'/60'/0'/0 once, then derive each address index i.
	basePath := []uint32{
		hardenedOffset + 44,
		hardenedOffset + 60,
		hardenedOffset + 0,
		0,
	}
	curKey, curChainCode := masterKey, masterChainCode
	for _, idx := range basePath {
		curKey, curChainCode, err = deriveChildPrivKey(curKey, curChainCode, idx)
		if err != nil {
			return nil, fmt.Errorf("derive path component %d: %w", idx, err)
		}
	}

	accounts := make(map[common.Address]*accountEntry, count)
	for i := range count {
		childKeyBytes, _, err := deriveChildPrivKey(curKey, curChainCode, uint32(i))
		if err != nil {
			return nil, fmt.Errorf("derive account index %d: %w", i, err)
		}
		privKey, err := crypto.ToECDSA(childKeyBytes)
		if err != nil {
			return nil, fmt.Errorf("convert private key for index %d: %w", i, err)
		}
		addr := crypto.PubkeyToAddress(privKey.PublicKey)
		accounts[addr] = &accountEntry{privateKey: privKey}
	}

	return &KeyStore{accounts: accounts}, nil
}

// Acquire returns the private key for addr along with an unlock function that releases
// the per-account mutex. Callers must invoke unlock once nonce assignment and broadcast complete.
func (ks *KeyStore) Acquire(addr common.Address) (*ecdsa.PrivateKey, func(), error) {
	entry, ok := ks.accounts[addr]
	if !ok {
		return nil, nil, fmt.Errorf("%w: %s", ErrUnknownAccount, addr.Hex())
	}
	entry.mu.Lock()
	return entry.privateKey, entry.mu.Unlock, nil
}

// Has reports whether addr is present in the KeyStore.
func (ks *KeyStore) Has(addr common.Address) bool {
	_, ok := ks.accounts[addr]
	return ok
}

func masterKeyFromSeed(seed []byte) ([]byte, []byte, error) {
	mac := hmac.New(sha512.New, []byte("Bitcoin seed"))
	mac.Write(seed)
	sum := mac.Sum(nil)

	keyBytes := sum[:32]
	chainCode := sum[32:]

	curveN := crypto.S256().Params().N
	keyInt := new(big.Int).SetBytes(keyBytes)
	if keyInt.Sign() == 0 || keyInt.Cmp(curveN) >= 0 {
		return nil, nil, errors.New("invalid master key derived from seed")
	}

	return keyBytes, chainCode, nil
}

func deriveChildPrivKey(parentKey, parentChainCode []byte, index uint32) ([]byte, []byte, error) {
	var data [37]byte
	if index >= hardenedOffset {
		data[0] = 0x00
		copy(data[1:33], parentKey)
	} else {
		privKey, err := crypto.ToECDSA(parentKey)
		if err != nil {
			return nil, nil, fmt.Errorf("parse parent key: %w", err)
		}
		compressedPub := crypto.CompressPubkey(&privKey.PublicKey)
		copy(data[0:33], compressedPub)
	}
	binary.BigEndian.PutUint32(data[33:37], index)

	mac := hmac.New(sha512.New, parentChainCode)
	mac.Write(data[:])
	sum := mac.Sum(nil)

	il := new(big.Int).SetBytes(sum[:32])
	ir := sum[32:]

	curveN := crypto.S256().Params().N
	if il.Cmp(curveN) >= 0 {
		return nil, nil, errors.New("derived child key >= curve order")
	}

	childInt := new(big.Int).Add(il, new(big.Int).SetBytes(parentKey))
	childInt.Mod(childInt, curveN)
	if childInt.Sign() == 0 {
		return nil, nil, errors.New("derived child key is zero")
	}

	childBytes := make([]byte, 32)
	childInt.FillBytes(childBytes)
	return childBytes, ir, nil
}
