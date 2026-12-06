#!/usr/bin/env bash
set -euo pipefail

API_URL="${API_URL:-http://localhost:8080}"
BESU_RPC_URL="${BESU_RPC_URL:-http://localhost:8545}"

CREATOR="0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
DESTINATION="0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
DONOR_1="0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
DONOR_2="0x90F79bf6EB2c4f870365E785982E1f101E93b906"
DONOR_3="0x15d34AAf54267DB7D7c367839AAf71A00a2C6A65"

post_json() {
  local url="$1"
  curl -sS -X POST "$url" \
    -H "Content-Type: application/json" \
    -d @-
}

api_post() {
  local path="$1"
  post_json "$API_URL$path"
}

dump_balances() {
  for addr in "$CREATOR" "$DESTINATION" "$DONOR_1" "$DONOR_2" "$DONOR_3"; do
    echo -n "$addr: "
    post_json "$BESU_RPC_URL" <<EOF
{"jsonrpc":"2.0","method":"eth_getBalance","params":["$addr","latest"],"id":1}
EOF
    echo
  done
}

echo "--- Initial Balances ---"
dump_balances

echo "--- Creating 10s Campaign (creator -> destination) ---"
CREATE_RESP=$(api_post "/campaigns" <<EOF
{
  "from": "$CREATOR",
  "destination": "$DESTINATION",
  "durationSeconds": 10
}
EOF
)
echo "$CREATE_RESP"

CAMPAIGN_ADDR=$(printf '%s' "$CREATE_RESP" | jq -r '.contractAddress')
if [[ -z "$CAMPAIGN_ADDR" || "$CAMPAIGN_ADDR" == "null" ]]; then
  echo "Failed to extract contractAddress" >&2
  exit 1
fi

echo "--- Donor 1 Donates 1 ETH ---"
api_post "/campaigns/$CAMPAIGN_ADDR/donate" <<EOF
{
  "from": "$DONOR_1",
  "value": "1000000000000000000"
}
EOF

echo "--- Donor 2 Donates 2 ETH ---"
api_post "/campaigns/$CAMPAIGN_ADDR/donate" <<EOF
{
  "from": "$DONOR_2",
  "value": "2000000000000000000"
}
EOF

echo "--- Campaign Status (Active) ---"
curl -sS "$API_URL/campaigns/$CAMPAIGN_ADDR"

echo "--- Sleeping 10s for Campaign to Expire ---"
sleep 10

echo "--- Donor 3 Attempts Late Donation (Expected Failure) ---"
api_post "/campaigns/$CAMPAIGN_ADDR/donate" <<EOF
{
  "from": "$DONOR_3",
  "value": "1000000000000000000"
}
EOF

echo "--- Creator Ends Campaign ---"
api_post "/campaigns/$CAMPAIGN_ADDR/end" <<EOF
{
  "from": "$CREATOR"
}
EOF

echo "--- Campaign Status (Ended) ---"
curl -sS "$API_URL/campaigns/$CAMPAIGN_ADDR"

echo "--- Final Balances ---"
dump_balances
