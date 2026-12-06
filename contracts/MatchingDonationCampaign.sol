// SPDX-License-Identifier: MIT
pragma solidity =0.8.38;

/// @title MatchingDonationCampaign
/// @notice Collects ETH donations during a fixed duration and transfers the full
///         contract balance to a pre-registered destination once the campaign ends.
contract MatchingDonationCampaign {
    error InvalidDestination();
    error InvalidDuration();
    error ZeroDonation();
    error CampaignExpired(uint256 deadline, uint256 currentTimestamp);
    error CampaignNotEndedYet(uint256 deadline, uint256 currentTimestamp);
    error CampaignAlreadyEnded();
    error PayoutTransferFailed();

    event DonationReceived(
        address indexed donor,
        uint256 amount
    );
    event CampaignEnded(
        address indexed caller,
        address indexed destination,
        uint256 amountTransferred
    );

    address public immutable creator;
    address payable public immutable destination;
    uint256 public immutable deadline;

    bool public ended;

    constructor(address payable _destination, uint256 _durationSeconds) {
        if (_destination == address(0)) {
            revert InvalidDestination();
        }
        if (_durationSeconds == 0) {
            revert InvalidDuration();
        }

        creator = msg.sender;
        destination = _destination;
        deadline = block.timestamp + _durationSeconds;
    }

    /// @notice Accept ETH donations during the active campaign window.
    receive() external payable {
        if (ended || block.timestamp >= deadline) {
            revert CampaignExpired(deadline, block.timestamp);
        }
        if (msg.value == 0) {
            revert ZeroDonation();
        }

        emit DonationReceived(msg.sender, msg.value);
    }

    /// @notice Finalize the campaign once the deadline has passed and transfer
    ///         the entire contract balance to the destination address.
    function endCampaign() external {
        if (block.timestamp < deadline) {
            revert CampaignNotEndedYet(deadline, block.timestamp);
        }
        if (ended) {
            revert CampaignAlreadyEnded();
        }

        ended = true;

        uint256 payout = address(this).balance;
        if (payout > 0) {
            (bool ok, ) = destination.call{value: payout}("");
            if (!ok) {
                revert PayoutTransferFailed();
            }
        }

        emit CampaignEnded(msg.sender, destination, payout);
    }

    /// @notice Return a snapshot of the campaign's configuration and current state.
    function getStatus()
        external
        view
        returns (
            address _creator,
            address _destination,
            uint256 _deadline,
            uint256 _balance,
            bool _ended
        )
    {
        return (
            creator,
            destination,
            deadline,
            address(this).balance,
            ended
        );
    }
}
