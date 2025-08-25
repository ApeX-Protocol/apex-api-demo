# -*- coding: utf-8 -*-
"""
ApeX Omni new-onboarding — minimal, production-lean demo
Deps: requests, eth-account, apexomni.zklink_sdk 
"""

import os
import json
import hashlib
import requests
from typing import Dict, Any
from eth_account import Account
from eth_account.messages import encode_defunct
from zklink import zklink_sdk as sdk

# --- Config (env-overridable) ---
BASE_URL  = os.getenv("APEX_BASE_URL", "https://qa.omni.apex.exchange/api")
CHAIN_ID  = int(os.getenv("APEX_CHAIN_ID", "84532"))
ETH_PRIV  = os.getenv("APEX_ETH_PRIV", "0xREPLACE_YOUR_EVM_PRIVATE_KEY")
ENV_HINT  = os.getenv("APEX_ENV", "").lower()
TIMEOUT_S = int(os.getenv("APEX_TIMEOUT", "20"))
EC_ORDER  = int("3618502788666131213697322783095070105526743751716087489154079457884512865583")

# --- Small utilities ---
def _headers() -> Dict[str, str]:
    return {"Content-Type": "application/json", "Platform": "WEB", "ENV": "GRAY"}

def _remove_0x(s: str) -> str:
    return s[2:] if isinstance(s, str) and s.startswith("0x") else s

def _is_testnet() -> bool:
    if ENV_HINT in ("qa", "test", "dev", "staging"):
        return True
    host = BASE_URL.lower()
    return any(k in host for k in ("qa.", "test", "staging"))

def _msg_header() -> str:
    return "ApeX Omni Testnet" if _is_testnet() else "ApeX Omni Mainnet"

def _post(url: str, payload: Dict[str, Any], headers: Dict[str, str]) -> requests.Response:
    r = requests.post(url, json=payload, headers=headers, timeout=TIMEOUT_S)
    r.raise_for_status()
    return r

def _generate_nonce(l2_key: str, eth_addr: str) -> str:
    r = _post(
        f"{BASE_URL}/v3/generate-nonce",
        {
            "l2Key": l2_key,
            "ethAddress": eth_addr,
            "chainId": CHAIN_ID,
            "category": "CATEGORY_API",
            "refresh": "true",  # ensure a fresh, unused nonce
        },
        _headers(),
    )
    data = r.json()
    nonce = (data.get("data") or {}).get("nonce")
    if not nonce:
        raise RuntimeError(json.dumps({"error": "Failed to get nonce", "resp": data}, ensure_ascii=False))
    return nonce

# --- Main entry ---
def main():
    if not ETH_PRIV or ETH_PRIV == "0xREPLACE_YOUR_EVM_PRIVATE_KEY":
        raise ValueError("Set env APEX_ETH_PRIV=0x<your_ethereum_private_key>")

    eth_addr = Account.from_key(ETH_PRIV).address

    # Derive seeds from EOA personal_sign over "<Header>\nAddress: <addr>"
    msg = f"{_msg_header()}\nAddress: {eth_addr}"
    sig = Account.sign_message(encode_defunct(text=msg), Account.from_key(ETH_PRIV).key).signature.hex()
    seeds = bytes.fromhex(sig.removeprefix("0x"))

    # Init zk signer and derive l2Key
    signer = sdk.ZkLinkSigner.new_from_seed(seeds)
    l2_key = signer.public_key()

    # Get nonce and compute signing materials
    nonce = _generate_nonce(l2_key, eth_addr)
    raw = f"{_remove_0x(l2_key)}{eth_addr}{nonce}".lower()
    bn1 = int(hashlib.sha256(raw.encode("utf-8")).hexdigest(), 16)
    sign_msg_no0x = format(bn1 % EC_ORDER, "x")
    api_key_hash = f"{bn1:x}|{sign_msg_no0x}"

    # MuSig over sign_msg (hex string bytes without 0x)
    sig_obj = signer.sign_musig(sign_msg_no0x.encode())
    apex_sig = sig_obj.signature if isinstance(sig_obj.signature, str) else sig_obj.signature()

    # Final onboarding (print only the final response)
    r = _post(
        f"{BASE_URL}/v3/new-onboarding",
        {
            "l2Key": l2_key,
            "ethereumAddress": eth_addr,
            "apiKeyHash": api_key_hash,
            "sourceFlag": "APEX",
            "platform": "pc",
            "walletName": "MetaMask",
            "category": "CATEGORY_API",
        },
        {**_headers(), "APEX-ETHEREUM-ADDRESS": eth_addr, "APEX-SIGNATURE": apex_sig},
    )
    print(json.dumps(r.json(), ensure_ascii=False, indent=2))

if __name__ == "__main__":
    main()
