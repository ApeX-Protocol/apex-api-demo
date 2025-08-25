// Apex Omni — Go new-onboarding minimal demo.
// Edit constants below, then `go run .`
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"apex-api-demo/zk"
	gethcrypto "github.com/ethereum/go-ethereum/crypto"
)

const (
	BaseURL    = "https://qa.omni.apex.exchange/api" // change if needed
	ChainID    = 84532                               // change if needed
	TimeoutSec = 20                                  // HTTP timeout seconds
	PrivHex    = "0xREPLACE_YOUR_EVM_PRIVATE_KEY"    // <-- put your EVM private key here
	ECOrder10  = "3618502788666131213697322783095070105526743751716087489154079457884512865583"
)

func main() {
	out, status, err := newOnboarding()
	if err != nil {
		ej := map[string]any{"error": err.Error()}
		if status != 0 {
			ej["status"] = status
		}
		b, _ := json.MarshalIndent(ej, "", "  ")
		fmt.Fprintln(os.Stderr, string(b))
		os.Exit(1)
	}
	fmt.Println(string(out))
}

func newOnboarding() ([]byte, int, error) {
	if PrivHex == "" || PrivHex == "0xREPLACE_YOUR_EVM_PRIVATE_KEY" || !strings.HasPrefix(strings.ToLower(PrivHex), "0x") {
		return nil, 0, errors.New("set PrivHex at top of file to your 0x-prefixed key")
	}

	// tiny helpers kept local for clarity
	postJSON := func(url string, payload map[string]any, hdr map[string]string) ([]byte, int, error) {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		cli := &http.Client{Timeout: time.Duration(TimeoutSec) * time.Second}
		res, err := cli.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode/100 != 2 {
			return data, res.StatusCode, fmt.Errorf("http %d: %s", res.StatusCode, string(data))
		}
		return data, res.StatusCode, nil
	}
	eip191Hash := func(msg []byte) []byte {
		prefix := []byte("\x19Ethereum Signed Message:\n" + strconv.Itoa(len(msg)))
		return gethcrypto.Keccak256(append(prefix, msg...))
	}
	personalSignHex := func(priv *ecdsa.PrivateKey, msg string) (string, error) {
		sig, err := gethcrypto.Sign(eip191Hash([]byte(msg)), priv)
		if err != nil {
			return "", err
		}
		sig[64] += 27
		return "0x" + hex.EncodeToString(sig), nil
	}
	pretty := func(b []byte) []byte {
		var buf bytes.Buffer
		if err := json.Indent(&buf, b, "", "  "); err != nil {
			return b
		}
		return buf.Bytes()
	}

	// EOA + address
	priv, err := gethcrypto.HexToECDSA(strings.TrimPrefix(PrivHex, "0x"))
	if err != nil {
		return nil, 0, fmt.Errorf("invalid private key: %w", err)
	}
	addr := gethcrypto.PubkeyToAddress(*priv.Public().(*ecdsa.PublicKey))

	// seeds from personal_sign("<Header>\nAddress: <addr>")
	header := "ApeX Omni Testnet" // switch to "ApeX Omni Mainnet" for mainnet flow
	msg := header + "\nAddress: " + addr.Hex()
	sigHex, err := personalSignHex(priv, msg)
	if err != nil {
		return nil, 0, fmt.Errorf("personal_sign failed: %w", err)
	}
	seeds, err := hex.DecodeString(strings.TrimPrefix(sigHex, "0x"))
	if err != nil {
		return nil, 0, fmt.Errorf("decode seeds: %w", err)
	}

	// zk signer (only two methods used)
	signer, err := zk.NewZkSignerFromSeeds(seeds)
	if err != nil {
		return nil, 0, err
	}
	l2Key := signer.PublicKey()
	if l2Key == "" {
		return nil, 0, errors.New("empty l2Key")
	}

	// nonce
	nonceResp, status, err := postJSON(
		BaseURL+"/v3/generate-nonce",
		map[string]any{
			"l2Key":      l2Key,
			"ethAddress": addr.Hex(),
			"chainId":    ChainID,
			"category":   "CATEGORY_API",
			"refresh":    "true",
		},
		map[string]string{
			"Content-Type": "application/json",
			"Platform":     "WEB",
			"ENV":          "GRAY",
		},
	)
	if err != nil {
		return pretty(nonceResp), status, err
	}
	var n struct {
		Data struct {
			Nonce string `json:"nonce"`
		} `json:"data"`
	}
	if err := json.Unmarshal(nonceResp, &n); err != nil || n.Data.Nonce == "" {
		return pretty(nonceResp), 0, fmt.Errorf("invalid nonce response")
	}
	nonce := n.Data.Nonce

	// apiKeyHash + MuSig
	raw := strings.ToLower(strings.TrimPrefix(l2Key, "0x") + addr.Hex() + nonce)
	h := sha256.Sum256([]byte(raw))
	hInt := new(big.Int).SetBytes(h[:])
	ecOrder, _ := new(big.Int).SetString(ECOrder10, 10)
	signInt := new(big.Int).Mod(hInt, ecOrder)
	signMsgNo0x := fmt.Sprintf("%x", signInt)
	apiKeyHash := fmt.Sprintf("%x|%s", hInt, signMsgNo0x)

	apexSig, err := signer.SignMuSig(signMsgNo0x)
	if err != nil || apexSig == "" {
		return nil, 0, fmt.Errorf("sign_musig failed: %v", err)
	}

	// final onboarding (stdout only)
	finalResp, status, err := postJSON(
		BaseURL+"/v3/new-onboarding",
		map[string]any{
			"l2Key":           l2Key,
			"ethereumAddress": addr.Hex(),
			"apiKeyHash":      apiKeyHash,
			"sourceFlag":      "APEX",
			"platform":        "pc",
			"walletName":      "MetaMask",
			"category":        "CATEGORY_API",
		},
		map[string]string{
			"Content-Type":          "application/json",
			"Platform":              "WEB",
			"ENV":                   "GRAY",
			"APEX-ETHEREUM-ADDRESS": addr.Hex(),
			"APEX-SIGNATURE":        apexSig,
		},
	)
	if err != nil {
		return pretty(finalResp), status, err
	}
	return pretty(finalResp), 0, nil
}
