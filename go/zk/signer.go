package zk

import (
	zksdk "apex-api-demo/zklink/sdk"
	"crypto/sha256"
	"fmt"
	"math/big"

	"github.com/shopspring/decimal"
)

type ZkSigner interface {
	PublicKey() string
	SignMuSig(msgNo0x string) (string, error)
	SignOrder(accountId int64, subAccountId uint8, slotId, nonce int64, pairId uint16, size, price big.Int, isBuy bool, takerFeeRate, makerFeeRate uint8) (string, error)
}

func NewZkSignerFromSeeds(seeds []byte) (ZkSigner, error) {
	s, err := zksdk.ZkLinkSignerNewFromSeed(seeds)
	if err != nil {
		return nil, fmt.Errorf("NewZkLinkSignerFromSeed failed: %w", err)
	}
	return &signerImpl{inner: s}, nil
}

type signerImpl struct{ inner *zksdk.ZkLinkSigner }

func (s *signerImpl) PublicKey() string { return s.inner.PublicKey() }

func (s *signerImpl) SignMuSig(msgNo0x string) (string, error) {
	out, err := s.inner.SignMusig([]byte(msgNo0x))
	if err != nil {
		return "", err
	}
	if out.Signature != "" {
		return out.Signature, nil
	}
	return "", fmt.Errorf("empty MuSig signature")
}

// getNonceFromClientId derives slotId and nonce from a clientId string via SHA-256.
func getNonceFromClientId(clientID string) (int64, int64) {
	hash := sha256.Sum256([]byte(clientID))
	dataBn := new(big.Int).SetBytes(hash[:])
	slotID := new(big.Int).Mod(dataBn, new(big.Int).SetUint64(1<<64-1))
	slotIDRes := new(big.Int).Div(slotID, new(big.Int).SetInt64(1<<32-1))
	nonce := new(big.Int).Mod(dataBn, new(big.Int).SetInt64(1<<32-1))
	return slotIDRes.Int64(), nonce.Int64()
}

// SignOrder signs a contract order using the MusigOrderSigning path.
// This matches the fixed SDK logic: uses actual settle decimals, ceil for fee rates.
func (s *signerImpl) SignOrder(accountId int64, subAccountId uint8, slotId, nonce int64, pairId uint16, size, price big.Int, isBuy bool, takerFeeRate, makerFeeRate uint8) (string, error) {
	builder := zksdk.ContractBuilder{
		AccountId:    zksdk.AccountId(accountId),
		SubAccountId: zksdk.SubAccountId(subAccountId),
		SlotId:       zksdk.SlotId(slotId),
		Nonce:        zksdk.Nonce(nonce),
		PairId:       zksdk.PairId(pairId),
		Size:         size,
		Price:        price,
		Direction:    isBuy,
		TakerFeeRate: takerFeeRate,
		MakerFeeRate: makerFeeRate,
		HasSubsidy:   false,
	}
	order := zksdk.NewContract(builder)
	txBytes := order.GetBytes()
	sig, err := s.inner.SignMusig(txBytes)
	if err != nil {
		return "", fmt.Errorf("sign musig failed: %w", err)
	}
	return sig.Signature, nil
}

// ScaleAmount scales a decimal string by 10^decimals and returns a big.Int.
func ScaleAmount(amount string, decimals int32) (*big.Int, error) {
	d, err := decimal.NewFromString(amount)
	if err != nil {
		return nil, fmt.Errorf("invalid decimal %q: %w", amount, err)
	}
	scaled := d.Mul(decimal.New(1, decimals))
	return scaled.BigInt(), nil
}

// ScaleFeeRate scales a fee rate string (e.g. "0.0005") by 10^4 and returns ceil as uint8.
func ScaleFeeRate(rate string) (uint8, error) {
	d, err := decimal.NewFromString(rate)
	if err != nil {
		return 0, fmt.Errorf("invalid fee rate %q: %w", rate, err)
	}
	scaled := d.Mul(decimal.New(1, 4)).Ceil()
	return uint8(scaled.IntPart()), nil
}

// DeriveSlotAndNonce derives slotId and nonce from clientId.
func DeriveSlotAndNonce(clientID string) (int64, int64) {
	return getNonceFromClientId(clientID)
}
