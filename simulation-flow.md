# Cascade Give Simulation

This provides and example flow of the full lifecycle of interaction with the CascadeGive microservice.

## Setup

Make sure the docker compose services are launced:

```bash
> docker-compose up
```

There are set of well known test Ethereum addresses and keys located in `./testing-keys.sh` with some useful names of various actors involved in the following simulation. Source the file into your shell:

```bash
> . ./testing-keys.sh
```

This service expects donations using ERC20 compliant tokens. For testing purposes, deploy the Cascade Give Token (CGT) in the local environment using the included tool. 

```bash
# Install the foundry toolset to get the `cast` tool
mise use foundry@latest

# Make sure to cgt-setup tool is built
mise setup

# Deploy the contract and fund tokens to all the actors
./backend/bin/cgt-setup $TOKEN_MGR_KEY $ORG_ADDR $MATCH1_ADDR $MATCH2_ADDR $DONOR1_ADDR $DONOR2_ADDR
```

## Campaign Cycle

```bash
# Save the address of the token deployed above:
TOKEN_ADDR=0x5FbDB2315678afecb367f032d93F642f64180aa3
CG_URL=http://localhost:8080
ETH_RPC_URL=http://localhost:8545

# Sign up the Organization with the setup

curl -sS $CG_URL/organizations -d @- <<EOF
{"name": "Good Org", "mission": "Good organization deserving your money"}
EOF

# Copy from the response, they will be different
ORG_API_TOKEN=2c540b6082a29a7c2e64ebb9f57961cb0f8a0f3bf9e2abb57c70273196018128
ORG_ID=07532148-7e75-4cc3-8a73-bf0ab15b504b
ORG_CG_ADDR=0x07A7d48E5FaD1055aDedC28c10cb96Cf0c5b8C6A

# Deploy a new campaign, be sure to adjust the end time to give enough time to
# run the donor commands, but it should end shortly so that the matching donations
# can be settled

curl -sS $CG_URL/organizations/$ORG_ID/campaigns \
-H "Authorization: Bearer $ORG_API_TOKEN" \
-d @- <<EOF
{
  "beneficiary": "$ORG_ADDR",
  "description": "1:1 cascading match pool",
  "end_time": "2026-12-10T13:18:00-05:00",
  "name": "Cascading match example",
  "token": "$TOKEN_ADDR"
}
EOF

CAMPAIGN_CONTRACT=0xa9a10DA12745aE16830bB908Fea6417CD6e9C205
NFT_ADDR=0x6896074F415B1df69b5b231d843304470Df8e4Db
CAMPAIGN_ID=1aa91be1-587a-4053-8092-c220b4518975

# Preview the unsigned transactions returned by the service
curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/matching-tx -d @- <<EOF | jq
{
  "amount": "7000000",
  "from": "$MATCH1_ADDR"
}
EOF

# Take a look at the components of the output to see the different parts.
# These are just the pre-packed transactions that the caller should run with their
# wallet. For this simulation we'll use the `cast` cli tool to stand in for the
# wallet. Since every command is two transactions and two things to copy out each,
# here is a little helper function to run it from the json directly

send_txs() {
  local pk="$1"
  jq -c '.transactions[]' | while IFS= read -r tx; do
    local to data
    to=$(jq -r '.to' <<< "$tx")
    data=$(jq -r '.data' <<< "$tx")
    cast send "$to" "0x$data" --private-key "$pk"
  done
}

# Beneficiary token balance to start
cast erc20 balance $TOKEN_ADDR $ORG_ADDR

# First matching donor, up to 7e6
cast erc20 balance $TOKEN_ADDR $MATCH1_ADDR

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/matching-tx -d @- <<EOF | send_txs $MATCH1_KEY
{
  "amount": "7000000",
  "from": "$MATCH1_ADDR"
}
EOF

cast erc20 balance $TOKEN_ADDR $MATCH1_ADDR

# Second matching donor, up to only 1e6
cast erc20 balance $TOKEN_ADDR $MATCH2_ADDR

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/matching-tx -d @- <<EOF | send_txs $MATCH2_KEY
{
  "amount": "1000000",
  "from": "$MATCH2_ADDR"
}
EOF

cast erc20 balance $TOKEN_ADDR $MATCH2_ADDR

# First donor, 2e6, triggering matching from both matching donors
cast erc20 balance $TOKEN_ADDR $DONOR1_ADDR 

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/donate-tx -d @- <<EOF | send_txs $DONOR1_KEY
{
  "amount": "2000000",
  "from": "$DONOR1_ADDR"
}
EOF

cast erc20 balance $TOKEN_ADDR $DONOR1_ADDR

# Second donor, 2e6, but only triggers from the larger matching donor (the first 
# donor fully consumed the matching contribution from MATCH2)

cast erc20 balance $TOKEN_ADDR $DONOR2_ADDR 

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/donate-tx -d @- <<EOF | send_txs $DONOR2_KEY
{
  "amount": "2000000",
  "from": "$DONOR2_ADDR"
}
EOF

cast erc20 balance $TOKEN_ADDR $DONOR2_ADDR

# A short time after the campaign ends

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/donors | jq

cast erc20 balance $TOKEN_ADDR $ORG_ADDR

cast erc20 balance $TOKEN_ADDR $MATCH1_ADDR
cast erc20 balance $TOKEN_ADDR $MATCH2_ADDR
cast erc20 balance $TOKEN_ADDR $DONOR1_ADDR
cast erc20 balance $TOKEN_ADDR $DONOR2_ADDR

curl -sS $CG_URL/campaigns/$CAMPAIGN_ID/nfts | jq

# Confirm nft on-chain
cast call $NFT_ADDR "balanceOf(address)" $DONOR1_ADDR
cast call $NFT_ADDR "ownerOf(uint256)" 1

cast call $NFT_ADDR "balanceOf(address)" $DONOR2_ADDR

# Allow the org to burn an NFT
curl -sS -X POST $CG_URL/organizations/$ORG_ID/campaigns/$CAMPAIGN_ID/nfts/1/burn \
-H "Authorization: Bearer $ORG_API_TOKEN"

cast call $NFT_ADDR "balanceOf(address)" $DONOR1_ADDR
cast call $NFT_ADDR "ownerOf(uint256)" 1

# Since token 1 is burned, the call should error and revert
```
