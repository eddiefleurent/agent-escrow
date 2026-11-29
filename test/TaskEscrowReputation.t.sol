// SPDX-License-Identifier: MIT
pragma solidity ^0.8.34;

import {BaseEscrowTest} from "./BaseEscrowTest.sol";
import {TaskEscrow} from "../src/TaskEscrow.sol";
import {TaskEscrowFactory} from "../src/TaskEscrowFactory.sol";
import {Vm} from "forge-std/Vm.sol";

contract SyncProbeWorker {
    TaskEscrowFactory private factory;
    TaskEscrow private escrow;
    uint256 private escrowId;

    bool public attemptedSync;
    bool public syncSucceeded;
    bool public observedNotReady;
    uint8 public observedOutcome;

    function configure(TaskEscrowFactory factory_, TaskEscrow escrow_, uint256 escrowId_) external {
        factory = factory_;
        escrow = escrow_;
        escrowId = escrowId_;
    }

    function submit(TaskEscrow escrow_) external {
        escrow_.submit(keccak256("probe"), "ipfs://probe", bytes32(0));
    }

    receive() external payable {
        attemptedSync = true;
        observedOutcome = escrow.terminalOutcome();
        try factory.syncOutcome(escrowId) {
            syncSucceeded = true;
        } catch (bytes memory revertData) {
            if (revertData.length >= 4) {
                bytes4 selector;
                assembly {
                    selector := mload(add(revertData, 32))
                }
                observedNotReady = selector == TaskEscrowFactory.OutcomeNotReady.selector;
            }
        }
    }
}

contract RejectingWorker {
    function submit(TaskEscrow escrow_) external {
        escrow_.submit(keccak256("rejecting"), "ipfs://rejecting", bytes32(0));
    }

    receive() external payable {
        revert();
    }
}

contract TaskEscrowReputationTest is BaseEscrowTest {
    uint8 private constant COMPLETED = 1;
    uint8 private constant DISPUTED = 2;
    uint8 private constant FAILED = 3;

    function setUp() public override {
        super.setUp();
        vm.deal(buyer, 100 ether);
        vm.deal(worker, 10 ether);
        vm.deal(backup, 10 ether);
    }

    function testApprovalDoesNotDependOnFactoryAndSyncRecordsCompleted() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);

        uint256 snapshotId = vm.snapshotState();
        // Runtime bytecode that always reverts: PUSH1 0, PUSH1 0, REVERT.
        vm.etch(address(factory), hex"60006000fd");
        _approve(escrow);

        assertEq(escrow.terminalOutcome(), COMPLETED);
        assertEq(uint256(escrow.status()), uint256(TaskEscrow.Status.Settled));
        assertTrue(vm.revertToState(snapshotId));

        vm.expectEmit(false, false, false, true, address(escrow));
        emit TaskEscrow.OutcomeReady(COMPLETED);
        _approve(escrow);
        assertEq(escrow.terminalOutcome(), COMPLETED);
        assertEq(escrow.terminalOutcomeAt(), uint40(block.timestamp));
        assertEq(uint256(escrow.status()), uint256(TaskEscrow.Status.Settled));
        _assertWorkerReputation(worker, 0, 0, 0);
        _assertBuyerReputation(0, 0, 0);

        vm.prank(address(0xBEEF));
        factory.syncOutcome(escrowId);
        assertTrue(factory.outcomeRecorded(escrowId));
        _assertWorkerReputation(worker, 1, 0, 0);
        _assertBuyerReputation(1, 0, 0);
    }

    function testVerifierApprovalPublishesCompletedForSeparateSync() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);
        vm.prank(verifier);
        escrow.castVerifierVote(true, "");

        assertEq(escrow.terminalOutcome(), COMPLETED);
        _assertWorkerReputation(worker, 0, 0, 0);
        _assertBuyerReputation(0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 1, 0, 0);
        _assertBuyerReputation(1, 0, 0);
    }

    function testOutcomeRecordedEventsAreEmittedOnlyDuringSync() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);
        _approve(escrow);
        uint64 publishedAt = uint64(block.timestamp);
        _assertWorkerReputation(worker, 0, 0, 0);

        vm.warp(block.timestamp + 100);
        vm.expectEmit(true, true, false, true, address(factory));
        emit TaskEscrowFactory.OutcomeRecorded(escrowId, worker, "worker", "completed", publishedAt);
        vm.expectEmit(true, true, false, true, address(factory));
        emit TaskEscrowFactory.OutcomeRecorded(escrowId, buyer, "buyer", "completed", publishedAt);
        factory.syncOutcome(escrowId);
    }

    function testReputationAccumulatesAcrossExplicitSyncs() public {
        (uint256 firstId, TaskEscrow first) = _createWithId(_defaultParams());
        _fundAndSubmit(first);
        _approve(first);
        factory.syncOutcome(firstId);

        (uint256 secondId, TaskEscrow second) = _createWithId(_defaultParams());
        _fundAndSubmit(second);
        vm.prank(verifier);
        second.castVerifierVote(true, "");
        factory.syncOutcome(secondId);

        (uint256 thirdId, TaskEscrow third) = _createWithId(_defaultParams());
        _fundAndSubmit(third);
        _dispute(third);
        _resolve(third, 5_000);
        factory.syncOutcome(thirdId);

        _assertWorkerReputation(worker, 2, 1, 0);
        _assertBuyerReputation(2, 1, 0);
    }

    function testThirdPartyRepeatedSyncRecordsCountersAndEventsOnlyOnce() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);
        _approve(escrow);

        vm.recordLogs();
        vm.prank(address(0xBEEF));
        factory.syncOutcome(escrowId);
        vm.prank(address(0xCAFE));
        factory.syncOutcome(escrowId);
        Vm.Log[] memory logs = vm.getRecordedLogs();

        uint256 outcomeEvents;
        bytes32 outcomeRecordedTopic = keccak256("OutcomeRecorded(uint256,address,string,string,uint64)");
        for (uint256 i; i < logs.length; i++) {
            if (logs[i].topics.length > 0 && logs[i].topics[0] == outcomeRecordedTopic) outcomeEvents++;
        }
        assertEq(outcomeEvents, 2);
        _assertWorkerReputation(worker, 1, 0, 0);
        _assertBuyerReputation(1, 0, 0);
    }

    function testUnregisteredIdAndUnsetOutcomeCannotBeSynchronized() public {
        vm.expectRevert(TaskEscrowFactory.NotRegisteredEscrow.selector);
        factory.syncOutcome(999);

        (uint256 escrowId,) = _createWithId(_defaultParams());
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        assertFalse(factory.outcomeRecorded(escrowId));
    }

    function testCreatedAndFundedStatesCannotPoisonLaterSync() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());

        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        _fund(escrow);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        _submit(escrow);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        assertFalse(factory.outcomeRecorded(escrowId));

        _approve(escrow);
        factory.syncOutcome(escrowId);
        assertTrue(factory.outcomeRecorded(escrowId));
        _assertWorkerReputation(worker, 1, 0, 0);
    }

    function testDisputeSettlementPublishesCanonicalOutcomeBeforeSync() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);
        _dispute(escrow);
        _resolve(escrow, 5_000);

        assertEq(escrow.terminalOutcome(), DISPUTED);
        _assertWorkerReputation(worker, 0, 0, 0);
        _assertBuyerReputation(0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 1, 0);
        _assertBuyerReputation(0, 1, 0);
    }

    function testSubmissionTimeoutPublishesFailedOutcomeAndSyncsSeparately() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fund(escrow);
        vm.warp(block.timestamp + DEFAULT_DEADLINE + 1);
        vm.prank(buyer);
        escrow.claimTimeoutRefund();

        assertEq(escrow.terminalOutcome(), FAILED);
        _assertWorkerReputation(worker, 0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 0, 1);
        _assertBuyerReputation(0, 0, 1);
    }

    function testArbitratorTimeoutPublishesDisputedOutcomeAndSyncsSeparately() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fundAndSubmit(escrow);
        _dispute(escrow);
        vm.warp(block.timestamp + ARB_TIMEOUT + 1);
        vm.prank(buyer);
        escrow.claimArbitratorTimeout();

        assertEq(escrow.terminalOutcome(), DISPUTED);
        _assertWorkerReputation(worker, 0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 1, 0);
        _assertBuyerReputation(0, 1, 0);
    }

    function testCreatedCancellationAndCreatedEmergencyCancellationPublishNoOutcome() public {
        (uint256 cancelId, TaskEscrow cancelled) = _createWithId(_defaultParams());
        vm.prank(buyer);
        cancelled.cancelBeforeFunding();
        assertEq(uint256(cancelled.status()), uint256(TaskEscrow.Status.Cancelled));
        assertEq(cancelled.terminalOutcome(), 0);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(cancelId);

        (uint256 emergencyId, TaskEscrow emergencyCancelled) = _createWithId(_defaultParams());
        vm.prank(owner);
        factory.freezeEscrow(emergencyId);
        vm.prank(owner);
        factory.emergencyResolve(emergencyId, 0);
        assertEq(uint256(emergencyCancelled.status()), uint256(TaskEscrow.Status.Cancelled));
        assertEq(emergencyCancelled.terminalOutcome(), 0);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(emergencyId);
    }

    function testFundedEmergencyResolutionPublishesDisputedOutcome() public {
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(_defaultParams());
        _fund(escrow);
        vm.prank(owner);
        factory.freezeEscrow(escrowId);
        vm.prank(owner);
        factory.emergencyResolve(escrowId, 5_000);

        assertEq(escrow.terminalOutcome(), DISPUTED);
        _assertWorkerReputation(worker, 0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 1, 0);
    }

    function testMilestonePartialProgressHasNoTerminalOutcomeUntilFinalMilestone() public {
        TaskEscrowFactory.CreateParams memory params =
            _withMilestones(_defaultParams(), 2, AMOUNT / 2, DEFAULT_DEADLINE);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        _submitMs(escrow, 0);
        _approveMs(escrow, 0);

        assertEq(escrow.terminalOutcome(), 0);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        assertFalse(factory.outcomeRecorded(escrowId));

        _submitMs(escrow, 1);
        vm.expectRevert(TaskEscrowFactory.OutcomeNotReady.selector);
        factory.syncOutcome(escrowId);
        _approveMs(escrow, 1);
        assertEq(escrow.terminalOutcome(), COMPLETED);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 1, 0, 0);
    }

    function testMilestoneMixedOutcomesPublishDisputedAndRecordOnlyAfterSync() public {
        TaskEscrowFactory.CreateParams memory params =
            _withMilestones(_defaultParams(), 2, AMOUNT / 2, DEFAULT_DEADLINE);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        _submitMs(escrow, 0);
        _approveMs(escrow, 0);
        vm.warp(uint256(params.submissionDeadline) + 1);
        vm.prank(buyer);
        escrow.claimMilestoneTimeoutRefund(1);

        assertEq(escrow.terminalOutcome(), DISPUTED);
        _assertWorkerReputation(worker, 0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 1, 0);
        _assertBuyerReputation(0, 1, 0);
    }

    function testAllCancelledMilestonesPublishFailedOutcome() public {
        TaskEscrowFactory.CreateParams memory params =
            _withMilestones(_defaultParams(), 2, AMOUNT / 2, DEFAULT_DEADLINE);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        vm.warp(uint256(params.submissionDeadline) + 1);
        vm.startPrank(buyer);
        escrow.claimMilestoneTimeoutRefund(0);
        escrow.claimMilestoneTimeoutRefund(1);
        vm.stopPrank();

        assertEq(escrow.terminalOutcome(), FAILED);
        _assertWorkerReputation(worker, 0, 0, 0);
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(worker, 0, 0, 1);
        _assertBuyerReputation(0, 0, 1);
    }

    function testAbortRemainingRejectsUnresolvedDisputeWithoutPublishingOutcome() public {
        TaskEscrowFactory.CreateParams memory params =
            _withMilestones(_defaultParams(), 2, AMOUNT / 2, DEFAULT_DEADLINE);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        vm.warp(uint256(params.milestones[0].submissionDeadline) + 1);
        vm.prank(buyer);
        escrow.claimMilestoneTimeoutRefund(0);
        _submitMs(escrow, 1);
        _disputeMs(escrow, 1);

        vm.expectRevert(TaskEscrow.InvalidState.selector);
        vm.prank(buyer);
        escrow.abortRemainingMilestones();

        assertEq(uint256(escrow.status()), uint256(TaskEscrow.Status.Funded));
        assertEq(escrow.terminalOutcome(), 0);
        assertEq(uint256(_milestoneStatus(escrow, 1)), uint256(TaskEscrow.MilestoneStatus.Disputed));
        assertFalse(factory.outcomeRecorded(escrowId));
        assertEq(address(escrow).balance, AMOUNT / 2);
    }

    function testDelayedBackupSyncCreditsBackupBuyerAndOriginalFailureOnce() public {
        TaskEscrowFactory.CreateParams memory params = _withBackup(_defaultParams());
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        vm.warp(block.timestamp + DEFAULT_DEADLINE + 1);
        vm.prank(buyer);
        escrow.activateBackup();
        _submit(escrow);
        _approve(escrow);

        assertEq(escrow.terminalOutcome(), COMPLETED);
        _assertWorkerReputation(backup, 0, 0, 0);
        _assertWorkerReputation(worker, 0, 0, 0);
        _assertBuyerReputation(0, 0, 0);
        vm.prank(address(0xBEEF));
        factory.syncOutcome(escrowId);
        vm.prank(address(0xCAFE));
        factory.syncOutcome(escrowId);
        _assertWorkerReputation(backup, 1, 0, 0);
        _assertWorkerReputation(worker, 0, 0, 1);
        _assertBuyerReputation(1, 0, 0);
    }

    function testPayoutRecipientCanAttemptSyncBeforeOutcomePublication() public {
        SyncProbeWorker recipient = new SyncProbeWorker();
        TaskEscrowFactory.CreateParams memory params = _defaultParams();
        params.worker = address(recipient);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        recipient.configure(factory, escrow, escrowId);
        _fund(escrow);
        recipient.submit(escrow);

        vm.prank(buyer);
        escrow.approveByBuyer();

        assertTrue(recipient.attemptedSync());
        assertFalse(recipient.syncSucceeded());
        assertTrue(recipient.observedNotReady());
        assertEq(recipient.observedOutcome(), 0);
        assertEq(escrow.terminalOutcome(), COMPLETED);
        assertFalse(factory.outcomeRecorded(escrowId));
        factory.syncOutcome(escrowId);
        assertTrue(factory.outcomeRecorded(escrowId));
    }

    function testTransferFailureRollsBackTerminalOutcome() public {
        RejectingWorker recipient = new RejectingWorker();
        TaskEscrowFactory.CreateParams memory params = _defaultParams();
        params.worker = address(recipient);
        (uint256 escrowId, TaskEscrow escrow) = _createWithId(params);
        _fund(escrow);
        recipient.submit(escrow);

        vm.expectRevert();
        vm.prank(buyer);
        escrow.approveByBuyer();

        assertEq(escrow.terminalOutcome(), 0);
        assertEq(uint256(escrow.status()), uint256(TaskEscrow.Status.Submitted));
        assertFalse(factory.outcomeRecorded(escrowId));
        _assertBuyerReputation(0, 0, 0);
    }

    function _assertWorkerReputation(address account, uint32 completed, uint32 disputed, uint32 failed) private view {
        (uint32 actualCompleted, uint32 actualDisputed, uint32 actualFailed) = factory.getWorkerReputation(account);
        assertEq(actualCompleted, completed);
        assertEq(actualDisputed, disputed);
        assertEq(actualFailed, failed);
    }

    function _milestoneStatus(TaskEscrow escrow, uint256 index)
        private
        view
        returns (TaskEscrow.MilestoneStatus status)
    {
        (,,,,,,,,, status,) = escrow.milestones(index);
    }

    function _assertBuyerReputation(uint32 completed, uint32 disputed, uint32 failed) private view {
        (uint32 actualCompleted, uint32 actualDisputed, uint32 actualFailed) = factory.getBuyerReputation(buyer);
        assertEq(actualCompleted, completed);
        assertEq(actualDisputed, disputed);
        assertEq(actualFailed, failed);
    }
}
