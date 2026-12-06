// SPDX-License-Identifier: MIT
pragma solidity =0.8.38;

import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {ERC20} from "@openzeppelin/contracts/token/ERC20/ERC20.sol";

/// @title CascadeGiveToken
/// @notice Local development and testing ERC-20 token ("Cascade Give Token" / "CGT")
/// with owner-controlled minting.
contract CascadeGiveToken is ERC20, Ownable {
    constructor() ERC20("Cascade Give Token", "CGT") Ownable(msg.sender) {}

    /// @notice Mints `amount` CGT tokens to `to`. Callable only by the contract owner.
    function mint(address to, uint256 amount) external onlyOwner {
        _mint(to, amount);
    }
}
