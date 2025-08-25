// new-onboarding.min.js
// Ultra-minimal reference: single-function new-onboarding

'use strict';

const { Wallet } = require('ethers');
const axios = require('axios');
const { sha256 } = require('@noble/hashes/sha256');
const fs = require('fs');
const path = require('path');
const BN = require('bn.js');

/** --- Config (edit as needed) --- */
const API_URL   = 'https://qa.omni.apex.exchange/api/v3/new-onboarding';
const NONCE_API = 'https://qa.omni.apex.exchange/api/v3/generate-nonce';
const CHAIN_ID  = 84532; // example chain ID
const REQ_HEADERS = { 'Content-Type': 'application/json', Platform: 'WEB', ENV: 'GRAY' };
const EC_ORDER_DEC = '3618502788666131213697322783095070105526743751716087489154079457884512865583';

/** --- Helpers --- */
const remove0x = (s = '') => s.replace(/^0x/i, '');
const isTestnet = (url) => /qa\.|test|staging/i.test(url);
const onboardingHeader = (url) => (isTestnet(url) ? 'ApeX Omni Testnet' : 'ApeX Omni Mainnet');

/** Initialize zklink web sdk wasm */
async function initZklinkSdk() {
  const sdk = await import('./zklink/zklink-sdk-web.js');
  const wasmPath = path.resolve(__dirname, './zklink/zklink-sdk-web_bg.wasm');
  await sdk.default(fs.readFileSync(wasmPath));
  return sdk;
}

/** Single-entry onboarding flow; prints only final API response */
async function newOnboarding() {
  const sdk = await initZklinkSdk();

  // 1) Create ephemeral EOA; sign onboarding message with L1 (EIP-191)
  const wallet = Wallet.createRandom();
  const header = onboardingHeader(API_URL);
  const l1Msg  = `${header}\nAddress: ${wallet.address}\nAction: ApeX Omni Onboarding`;
  const l1Sig  = await wallet.signMessage(l1Msg);

  // 2) Init zk signer via RPC provider (only needs personal_sign)
  const provider = {
    request: async ({ method, params }) => {
      if (method === 'personal_sign') {
        const [msg] = params;
        return wallet.signMessage(msg);
      }
      throw new Error(`Unsupported method: ${method}`);
    },
    selectedAddress: wallet.address,
  };
  const rpcSigner = sdk.newRpcSignerWithProvider(provider);
  await rpcSigner.initZklinkSigner(l1Sig);

  // 3) Nonce challenge
  const l2Key = rpcSigner.getPubkey();
  const nonceResp = await axios.post(
    NONCE_API,
    {
      l2Key: l2Key,
      ethAddress: wallet.address,
      chainId: CHAIN_ID,
      category: 'CATEGORY_API',   // MUST match in onboarding payload
      refresh: 'true',            // ensure fresh nonce
    },
    { headers: REQ_HEADERS }
  );
  const nonce = nonceResp?.data?.data?.nonce;
  if (!nonce) throw new Error('Failed to get nonce');

  // 4) Build apiKeyHash and zk apiSignature (MuSig)
  const hashInput = `${remove0x(l2Key)}${wallet.address}${nonce}`.toLowerCase();
  const hashHex   = Buffer.from(sha256(Buffer.from(hashInput))).toString('hex');

  const ecOrder = new BN(EC_ORDER_DEC, 10);
  const hBn     = new BN(hashHex, 16);
  const signMsg = hBn.mod(ecOrder).toString(16);                 // hex (no 0x)
  const sigRes  = rpcSigner.signMusig(Buffer.from(signMsg));     // bytes of hex-string
  const apiSig  = typeof sigRes.signature === 'function' ? sigRes.signature() : sigRes.signature;
  if (!apiSig) throw new Error('signMusig returned invalid signature');

  const apiKeyHash = `${hBn.toString(16)}|${signMsg}`;

  // 5) Final onboarding (print only final response)
  const payload = {
    l2Key: l2Key,
    ethereumAddress: wallet.address,
    apiKeyHash: apiKeyHash,
    platform: 'pc',
    sourceFlag: 'APEX',
    walletName: 'MetaMask',
    category: 'CATEGORY_API',     // MUST match nonce request
  };
  const headers = {
    ...REQ_HEADERS,
    'APEX-ETHEREUM-ADDRESS': wallet.address,
    'APEX-SIGNATURE': apiSig,
  };

  const resp = await axios.post(API_URL, payload, { headers });
  console.log(JSON.stringify(resp.data, null, 2)); // single output
}

/** Run */
newOnboarding().catch((err) => {
  // Intentionally do not log extra info for success path; errors go to stderr
  if (err?.response) {
    console.error(
      `newOnboarding failed: ${err.response.status} ${JSON.stringify(err.response.data)}`
    );
  } else {
    console.error(`newOnboarding failed: ${err.message || String(err)}`);
  }
});
