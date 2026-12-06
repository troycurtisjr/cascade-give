// SPDX-License-Identifier: MIT
pragma solidity =0.8.38;

import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import {CampaignImpactNFT} from "./CampaignImpactNFT.sol";

/// @title Campaign
/// @notice Cascading matching-funds donation campaign backed by an ERC-20 token.
/// Deploys an associated CampaignImpactNFT owned by the Fundraising Organization.
contract Campaign {
    using SafeERC20 for IERC20;

    error ZeroAddress();
    error InvalidEndTime();
    error ZeroAmount();
    error CampaignAlreadyEnded();
    error CampaignNotYetEnded();
    error MatchingDonorAlreadyRegistered();
    error NoMatchingCommitment();

    event NewMatchingDonor(address indexed donor, uint256 amount);
    event Donation(address indexed donor, uint256 amount);
    event CampaignEnded();
    event MatchingDonationSettled(
        address indexed matchingDonor,
        uint256 matched,
        uint256 refunded
    );

    IERC20 public immutable token;
    uint64 public immutable endTime;
    address public immutable beneficiary;
    CampaignImpactNFT public immutable impactNFT;

    bool public ended;
    uint256 public totalDonated;
    mapping(address matchingDonor => uint256 commitment) public matchingCommitments;

    constructor(address token_, uint64 endTime_, address beneficiary_) {
        if (token_ == address(0) || beneficiary_ == address(0)) {
            revert ZeroAddress();
        }
        if (endTime_ <= block.timestamp) {
            revert InvalidEndTime();
        }

        token = IERC20(token_);
        endTime = endTime_;
        beneficiary = beneficiary_;
        impactNFT = new CampaignImpactNFT(msg.sender, address(this));
    }

    /// @notice Escrows `amount` tokens from `msg.sender` as an independent matching commitment.
    function registerMatchingDonor(uint256 amount) external {
        if (ended || block.timestamp >= endTime) {
            revert CampaignAlreadyEnded();
        }
        if (amount == 0) {
            revert ZeroAmount();
        }
        if (matchingCommitments[msg.sender] != 0) {
            revert MatchingDonorAlreadyRegistered();
        }

        matchingCommitments[msg.sender] = amount;
        token.safeTransferFrom(msg.sender, address(this), amount);

        emit NewMatchingDonor(msg.sender, amount);
    }

    /// @notice Transfers `amount` tokens from `msg.sender` directly to `beneficiary`
    /// and increments `totalDonated`.
    function donate(uint256 amount) external {
        if (ended || block.timestamp >= endTime) {
            revert CampaignAlreadyEnded();
        }
        if (amount == 0) {
            revert ZeroAmount();
        }

        totalDonated += amount;
        token.safeTransferFrom(msg.sender, beneficiary, amount);

        emit Donation(msg.sender, amount);
    }

    /// @notice Marks the campaign as ended once `endTime` has been reached.
    /// Idempotent if already ended.
    function endCampaign() public {
        if (block.timestamp < endTime) {
            revert CampaignNotYetEnded();
        }
        if (!ended) {
            ended = true;
            emit CampaignEnded();
        }
    }

    /// @notice Permissionlessly settles `matchingDonor`'s commitment once `endTime` has elapsed.
    function settleMatchingDonation(address matchingDonor) external {
        endCampaign();

        uint256 commitment = matchingCommitments[matchingDonor];
        if (commitment == 0) {
            revert NoMatchingCommitment();
        }

        matchingCommitments[matchingDonor] = 0;

        uint256 matched = commitment < totalDonated ? commitment : totalDonated;
        uint256 refunded = commitment - matched;

        if (matched > 0) {
            token.safeTransfer(beneficiary, matched);
        }
        if (refunded > 0) {
            token.safeTransfer(matchingDonor, refunded);
        }

        emit MatchingDonationSettled(matchingDonor, matched, refunded);
    }
}
