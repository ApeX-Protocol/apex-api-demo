// Apex Omni — Go create-order demo.
//
// Flow:
//  1. Init zk signer from seeds
//  2. Fetch account info (accountId, subAccountId, fee rates)
//  3. Fetch symbol meta (pairId, settle decimals)
//  4. Build and sign the order (ContractBuilder + MusigOrderSigning)
//  5. Submit via POST /api/v3/order (form-urlencoded + HMAC signature)
//
// Usage: cd create_order && go run .
package main

import (
	"apex-api-demo/zk"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ─── Configuration ───────────────────────────────────────────────────────────
const (
	BaseURL    = "https://qa.omni.apex.exchange"
	TimeoutSec = 20
)

// Credentials — replace or set via environment variables.
var (
	SeedsHex   = envOr("APEX_SEEDS_HEX", "")
	APIKey     = envOr("APEX_API_KEY", "")
	APISecret  = envOr("APEX_API_SECRET", "")
	Passphrase = envOr("APEX_PASSPHRASE", "")
)

// ─── Order parameters ────────────────────────────────────────────────────────
const (
	Symbol    = "BTC-USDT"
	Side      = "BUY"
	OrderType = "LIMIT"
	Size      = "0.001"
	Price     = "50000"
)

func main() {
	resp, err := createOrder()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(prettyJSON(resp))
}

func createOrder() ([]byte, error) {
	if SeedsHex == "" || APIKey == "" || APISecret == "" || Passphrase == "" {
		return nil, errors.New("set APEX_SEEDS_HEX, APEX_API_KEY, APEX_API_SECRET, APEX_PASSPHRASE")
	}

	// ── 1. Init zk signer from seeds ────────────────────────────────────
	seeds, err := hex.DecodeString(strings.TrimPrefix(SeedsHex, "0x"))
	if err != nil {
		return nil, fmt.Errorf("decode seeds: %w", err)
	}
	signer, err := zk.NewZkSignerFromSeeds(seeds)
	if err != nil {
		return nil, err
	}
	fmt.Println("l2Key:", signer.PublicKey())

	// ── 2. Fetch account info ────────────────────────────────────────────
	acctResp, err := apiGet("/api/v3/account")
	if err != nil {
		return nil, fmt.Errorf("get account: %w", err)
	}
	// fmt.Println("account response:", prettyJSON(acctResp))

	acctData := gjson(acctResp, "data")
	accountId := gjsonStr(acctData, "id")
	spotAcct := gjsonMap(acctData, "spotAccount")
	subAccountIdStr := gjsonStr(spotAcct, "defaultSubAccountId")
	contractAcct := gjsonMap(acctData, "contractAccount")
	takerFeeRate := gjsonStr(contractAcct, "takerFeeRate")
	makerFeeRate := gjsonStr(contractAcct, "makerFeeRate")
	if accountId == "" {
		return nil, fmt.Errorf("accountId not found in response")
	}
	fmt.Printf("accountId=%s subAccountId=%s takerFee=%s makerFee=%s\n",
		accountId, subAccountIdStr, takerFeeRate, makerFeeRate)

	// ── 3. Fetch symbol meta (pairId + settle decimals) ──────────────────
	symbolsResp, err := apiGetUnsigned("/api/v3/symbols")
	if err != nil {
		return nil, fmt.Errorf("get symbols: %w", err)
	}
	pairId, settleDecimals, err := findSymbolMeta(symbolsResp, Symbol)
	if err != nil {
		return nil, err
	}
	fmt.Printf("symbol=%s pairId=%d settleDecimals=%d\n", Symbol, pairId, settleDecimals)

	// ── 4. Build and sign the order ──────────────────────────────────────
	clientId := fmt.Sprintf("%d", time.Now().UnixNano())
	isBuy := strings.EqualFold(Side, "BUY")

	scaledSize, err := zk.ScaleAmount(Size, settleDecimals)
	if err != nil {
		return nil, fmt.Errorf("scale size: %w", err)
	}
	scaledPrice, err := zk.ScaleAmount(Price, settleDecimals)
	if err != nil {
		return nil, fmt.Errorf("scale price: %w", err)
	}

	takerFeeU8, err := zk.ScaleFeeRate(takerFeeRate)
	if err != nil {
		return nil, fmt.Errorf("scale taker fee: %w", err)
	}
	makerFeeU8, err := zk.ScaleFeeRate(makerFeeRate)
	if err != nil {
		return nil, fmt.Errorf("scale maker fee: %w", err)
	}

	accountIdInt, _ := new(big.Int).SetString(accountId, 10)
	accountIdMod := new(big.Int).Mod(accountIdInt, new(big.Int).SetInt64(1<<32-1)).Int64()

	subAccountId := uint8(0)
	if v, err := strconv.ParseUint(subAccountIdStr, 10, 8); err == nil {
		subAccountId = uint8(v)
	}

	slotId, nonce := zk.DeriveSlotAndNonce(clientId)

	fmt.Printf("signing: accountId=%d subAccountId=%d slotId=%d nonce=%d pairId=%d isBuy=%t takerFee=%d makerFee=%d\n",
		accountIdMod, subAccountId, slotId, nonce, pairId, isBuy, takerFeeU8, makerFeeU8)
	fmt.Printf("scaledSize=%s scaledPrice=%s\n", scaledSize.String(), scaledPrice.String())

	signature, err := signer.SignOrder(
		accountIdMod, subAccountId,
		slotId, nonce,
		pairId,
		*scaledSize, *scaledPrice,
		isBuy,
		takerFeeU8, makerFeeU8,
	)
	if err != nil {
		return nil, fmt.Errorf("sign order: %w", err)
	}
	fmt.Println("signature:", signature)

	// ── 5. Compute limitFee and expiration ───────────────────────────────
	limitFee := calcLimitFee(Price, Size, takerFeeRate)
	expiration := time.Now().Add(9 * 24 * time.Hour).UnixMilli()

	// ── 6. Submit order (form-urlencoded + HMAC) ─────────────────────────
	params := map[string]string{
		"symbol":     Symbol,
		"side":       Side,
		"type":       OrderType,
		"size":       Size,
		"price":      Price,
		"clientId":   clientId,
		"signature":  signature,
		"limitFee":   limitFee,
		"expiration": strconv.FormatInt(expiration, 10),
		"reduceOnly": "false",
	}
	return apiPost("/api/v3/order", params)
}

// ─── Symbol meta resolution ──────────────────────────────────────────────────

func findSymbolMeta(symbolsResp []byte, symbol string) (uint16, int32, error) {
	var rawResp map[string]interface{}
	if err := json.Unmarshal(symbolsResp, &rawResp); err != nil {
		return 0, 0, fmt.Errorf("parse symbols: %w", err)
	}
	data, _ := rawResp["data"].(map[string]interface{})
	if data == nil {
		return 0, 0, fmt.Errorf("no data in symbols response")
	}

	// Build token decimals map from spotConfig.assets[].decimals
	tokenDecimals := map[string]int32{}
	if spotCfg, ok := data["spotConfig"].(map[string]interface{}); ok {
		if assets, ok := spotCfg["assets"].([]interface{}); ok {
			for _, a := range assets {
				am, _ := a.(map[string]interface{})
				token := fmt.Sprint(am["token"])
				if dec, ok := am["decimals"].(float64); ok && token != "" {
					tokenDecimals[token] = int32(dec)
				}
			}
		}
	}

	// Search contractConfig.perpetualContract / predictionContract / prelaunchContract
	cc, _ := data["contractConfig"].(map[string]interface{})
	if cc == nil {
		return 0, 0, fmt.Errorf("no contractConfig in symbols response")
	}
	for _, key := range []string{"perpetualContract", "predictionContract", "prelaunchContract"} {
		contracts, _ := cc[key].([]interface{})
		for _, c := range contracts {
			cm, _ := c.(map[string]interface{})
			name := fmt.Sprint(cm["symbol"])
			if name == "" || name == "<nil>" {
				name = fmt.Sprint(cm["crossSymbolName"])
			}
			if !strings.EqualFold(name, symbol) {
				continue
			}
			// l2PairId is the actual pair ID used for signing (may be string or number)
			pairId := uint16(0)
			if v, ok := cm["l2PairId"]; ok && v != nil {
				switch tv := v.(type) {
				case float64:
					pairId = uint16(tv)
				case string:
					if n, err := strconv.ParseUint(tv, 10, 16); err == nil {
						pairId = uint16(n)
					}
				}
			}
			settleAsset := fmt.Sprint(cm["settleAssetId"])
			decimals, ok := tokenDecimals[settleAsset]
			if !ok {
				decimals = 18 // fallback: USDT on omni is 18 decimals
			}
			return pairId, decimals, nil
		}
	}
	return 0, 0, fmt.Errorf("symbol %q not found", symbol)
}

// ─── HTTP helpers (HMAC signed, form-urlencoded) ─────────────────────────────

func apiGet(path string) ([]byte, error) {
	url := strings.TrimRight(BaseURL, "/") + path
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	ts := fmt.Sprintf("%d", time.Now().UnixMilli())
	// GET signed: sign with empty params, method uppercase
	sig := hmacSign(ts, "GET", path, "")
	req.Header.Set("APEX-SIGNATURE", sig)
	req.Header.Set("APEX-TIMESTAMP", ts)
	req.Header.Set("APEX-API-KEY", APIKey)
	req.Header.Set("APEX-PASSPHRASE", Passphrase)
	return doHTTP(req)
}

func apiGetUnsigned(path string) ([]byte, error) {
	url := strings.TrimRight(BaseURL, "/") + path
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	return doHTTP(req)
}

func apiPost(path string, params map[string]string) ([]byte, error) {
	ts := fmt.Sprintf("%d", time.Now().UnixMilli())
	dataString := buildSortedKV(params)
	sig := hmacSign(ts, "POST", path, dataString)

	url := strings.TrimRight(BaseURL, "/") + path
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(dataString))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	req.Header.Set("APEX-SIGNATURE", sig)
	req.Header.Set("APEX-TIMESTAMP", ts)
	req.Header.Set("APEX-API-KEY", APIKey)
	req.Header.Set("APEX-PASSPHRASE", Passphrase)
	return doHTTP(req)
}

func doHTTP(req *http.Request) ([]byte, error) {
	cli := &http.Client{Timeout: time.Duration(TimeoutSec) * time.Second}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return data, fmt.Errorf("http %d: %s", resp.StatusCode, string(data))
	}
	return data, nil
}

// ─── HMAC signature (matches SDK signCompat) ─────────────────────────────────
// message = timestamp + METHOD + path + sortedKV(params)
// key     = base64(secret)
// sig     = base64(hmac-sha256(key, message))

func hmacSign(timestamp, method, path, dataString string) string {
	message := timestamp + method + path + dataString
	key := base64.StdEncoding.EncodeToString([]byte(APISecret))
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(message))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func buildSortedKV(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		if m[k] == "" {
			continue
		}
		if i > 0 {
			sb.WriteByte('&')
		}
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(m[k])
	}
	return sb.String()
}

// ─── Utility functions ───────────────────────────────────────────────────────

func calcLimitFee(price, size, feeRate string) string {
	p, _ := decimal.NewFromString(price)
	s, _ := decimal.NewFromString(size)
	f, _ := decimal.NewFromString(feeRate)
	fee := p.Mul(s).Mul(f)
	scale := decimal.New(1, 6)
	return fee.Mul(scale).Ceil().Div(scale).StringFixed(6)
}

func prettyJSON(b []byte) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, b, "", "  "); err != nil {
		return string(b)
	}
	return buf.String()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func gjson(data []byte, keys ...string) map[string]interface{} {
	var m map[string]interface{}
	json.Unmarshal(data, &m)
	for _, k := range keys {
		if sub, ok := m[k].(map[string]interface{}); ok {
			m = sub
		} else {
			return nil
		}
	}
	return m
}

func gjsonMap(m map[string]interface{}, key string) map[string]interface{} {
	if m == nil {
		return nil
	}
	if sub, ok := m[key].(map[string]interface{}); ok {
		return sub
	}
	return nil
}

func gjsonStr(m map[string]interface{}, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}
