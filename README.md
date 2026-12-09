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

## Development

This project uses `mise` to make installing cli requirements and running tasks easier. To get started, ensure [mise is installed](https://mise.jdx.dev/installing-mise.html) and then run:

```shell
> mise install
> mise build

# Run tests
> mise test
```

### Local Simulation

For a full local simulation a docker-compose file is provided. This launches a private local blockchain instance using Besu, a local postgres database, and a container running the microservice. 

```shell
> docker-compose up
```

The API will be available at http://localhost:8080, with a useful API UI at http://localhost:8080/ui.
