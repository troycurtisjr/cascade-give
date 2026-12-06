// SPDX-License-Identifier: MIT
pragma solidity =0.8.38;

import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {ERC721} from "@openzeppelin/contracts/token/ERC721/ERC721.sol";

interface ICampaign {
    function ended() external view returns (bool);
}

/// @title CampaignImpactNFT
/// @notice ERC-721 Impact NFT contract deployed per Campaign and owned by the
/// Fundraising Organization to record unlocked matching funds per (donor, matchingDonor).
contract CampaignImpactNFT is ERC721, Ownable {
    struct ImpactData {
        address donor;
        address matchingDonor;
        uint256 impactAmount;
    }

    error ZeroAddress();
    error ZeroAmount();
    error CampaignNotEnded();
    error DuplicateImpactNFT(address donor, address matchingDonor);

    event ImpactMinted(
        uint256 indexed tokenId,
        address indexed donor,
        address indexed matchingDonor,
        uint256 impactAmount
    );

    event ImpactBurned(
        uint256 indexed tokenId,
        address indexed donor,
        address indexed matchingDonor
    );

    address public immutable campaign;
    uint256 private _nextTokenId = 1;

    mapping(uint256 tokenId => ImpactData) public impactData;
    mapping(address donor => mapping(address matchingDonor => bool)) public hasActiveImpactNFT;

    constructor(
        address initialOwner,
        address campaignAddress
    ) ERC721("Campaign Impact NFT", "IMPACT") Ownable(initialOwner) {
        if (campaignAddress == address(0)) {
            revert ZeroAddress();
        }
        campaign = campaignAddress;
    }

    /// @notice Mints an Impact NFT to `donor` recording `impactAmount` unlocked from `matchingDonor`.
    /// Only callable by the owning Organization after the associated Campaign has ended.
    function mint(
        address donor,
        address matchingDonor,
        uint256 impactAmount
    ) external onlyOwner returns (uint256 tokenId) {
        if (!ICampaign(campaign).ended()) {
            revert CampaignNotEnded();
        }
        if (donor == address(0) || matchingDonor == address(0)) {
            revert ZeroAddress();
        }
        if (impactAmount == 0) {
            revert ZeroAmount();
        }
        if (hasActiveImpactNFT[donor][matchingDonor]) {
            revert DuplicateImpactNFT(donor, matchingDonor);
        }

        tokenId = _nextTokenId++;
        hasActiveImpactNFT[donor][matchingDonor] = true;
        impactData[tokenId] = ImpactData({
            donor: donor,
            matchingDonor: matchingDonor,
            impactAmount: impactAmount
        });

        _mint(donor, tokenId);
        emit ImpactMinted(tokenId, donor, matchingDonor, impactAmount);
    }

    /// @notice Burns an existing Impact NFT and clears its (donor, matchingDonor) active lock
    /// so a corrected NFT may be minted if needed.
    function burn(uint256 tokenId) external onlyOwner {
        _requireOwned(tokenId);

        ImpactData memory data = impactData[tokenId];
        delete hasActiveImpactNFT[data.donor][data.matchingDonor];
        delete impactData[tokenId];

        _burn(tokenId);
        emit ImpactBurned(tokenId, data.donor, data.matchingDonor);
    }
}
