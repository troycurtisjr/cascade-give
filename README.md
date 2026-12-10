# Cascade Give dApp

This is a simple microservice that can help organizations manage matching fund donation drives using ERC20 compliate token on the Ethereum blockchain. Matching donations are frequently used to help boost donations to organizations, where one or more major donors commits to matching any donations made during a certain campaign, up to a specified amount. This microservice makes that happen using smart contracts deployed on Ethereum where the progress of the campaign and the status of the matching donors is transparent, and committed by the smart contract.

## Service

### High-Level User Flow

- First an organization creates a new account with the service
- Then the organization creates one or more donation campaigns, specifying a duration, and a particular ERC20 compliant Token to use as currency
- Donors wishing to commit to matching donation can discover active campaigns and commit their corresponding tokens to them
- Donors wishing to donate directly can discover active campaigns and donate their tokens to them
- When the campaign ends: 
  - all matching donor accounts are settled
  - the matching token amounts transfer to the organization's account, and the remainder returns to the matching donor
  - Each donor that donated during the campaign receives an NFT tied to the campaign for each matching donation their own donation "cascaded" to, thereby increasing the impact of their donation

### Implementation tour

- The microservice is written in Go, and the implementation can be found in `backend/`
- All state is stored in an associated PostgreSQL database
- When organizations create an account in the system, a new Ethereum key is generated specifically for use with the service
  - The organization should also have their own Ethereum address to receive the donated tokens at the end of the campaign
- Donors should have their own Ethereum addresses, with existing balances of the right token, in order to donate to campaigns
  - The microservice is used to discover active campaigns to contribute to, and will return to donors the necessary set of transactions that their wallet must sign and broadcast to complete the donation

There is a fair bit of scaffolding code which does a lot of the marshalling between data representation, connecting between routes, and mocks for testing. While important, it is mechanical and largely generated. Here are the highlights of the true core of the functionality:

- `contracts/*.sol`
  - These are the Solidity files that implement the on-chain contracts that are the central purpose of this service
- `backend/internal/db/migrations/001_init.sql`
  - This sql file defines all the database tables, to give the full picture of the underlying data models
- `backend/internal/server/openapi.yaml`
  - This is the OpenAPI spec for the microservice API. It contains the complete API structure and documentation.
- `backend/internal/eth/{rpc.go,signer.go}`
  - These are the core Ethereum interaction modules. `Client.Transact()` has the full transaction interaction life cycle. Packing, signing, sending over RPC, and waiting for the receipts.
- `backend/internal/app/app.go`
  - `CreateOrganization()`
    - Creates a new organization in the database, generating an API Token for write operations and a dedicated Ethereum address.
  - `CreateCampaign()`
    - Deploys the campaign contracts, and registers it with the database
  - `BuildMatchingTx()`
    - Builds the transactions that a matching donor needs to sign to register as a matching donor
  - `BuildDonateTx()`
    - Builds the transaction that a direct donor needs to sign to donate to the campaign
- `backend/internal/monitor/monitor.go`
  - Polls the blocks on chain looking for events from registered campaigns.
    - Records observed Matching Donors and Donors for the campaign (`scanCampaign()`)
    - Settles all the matching donors and mints NFTs once the campaign ends (`settleIfDue`)
- `backend/internal/monitor/minter.go`
  - Implements the NFT minting logic for each matching donor settlement. 

## Development

This project uses `mise` to make installing cli requirements and running tasks easier. To get started, ensure [mise is installed](https://mise.jdx.dev/installing-mise.html) and then run:

```bash
> mise install
> mise build

# Run tests
> mise test
```

### Manual alternatives

If you don't use `mise` and don't want to install it, alternatively you can run the commands manually. You will need solidity 0.8.38 installed, and you may have to create a simlink to `solc` named `solc-static`, which is what the `mise` install solidity command is named.  Once you have that:

```bash
cd backend
go generate ./...
go test ./...
go build -o bin/cascade-give ./cmd/cascade-give
```

### Local Simulation

For a full local simulation a docker-compose file is provided. This launches a private local blockchain instance using Besu, a local postgres database, and a container running the microservice. 

```bash
> docker-compose up
```

The API will be available at http://localhost:8080, with a useful API UI at http://localhost:8080/ui.

To shutdown the local simulation and clean up resources, run:

```bash
> docker-compose down -v
```

There is an full worked campaign example with API and on-chain calls available in [simulation-flow.md](./simulation-flow.md).
