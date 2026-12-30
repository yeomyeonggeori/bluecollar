package loop

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	completionGateStage          = "completion_gate"
	sendBacksPerGap              = 2
	workLeftUndoneReason         = "requested work was left undone"
	policyCodeFailWithoutBlocker = "fail_without_blocker"
	failWithoutBlockerQuestion   = "Nothing recorded so far stops this task, and there is budget left. Do the work if it can be done. If it cannot, call fail again and say why."
)

func (agentTurnRunner *AgentTurnRunner) judgeFinish(ctx context.Context, taskRunID string, request AgentTurnRequest, state agentTaskState, actionDocument turnActionDocument) completionGateResult {
	result := agentTurnRunner.validateCompletionGateWithChanges(ctx, taskRunID, request, state.Observations, state.DeliveredAttachmentPaths, actionDocument)
	if result.IsSatisfied || timesSentBackOver(result, state.Observations) < sendBacksPerGap {
		return result
	}
	return agentTurnRunner.closedOverItsGap(ctx, taskRunID, request, state.Observations, result)
}

func (agentTurnRunner *AgentTurnRunner) closedOverItsGap(ctx context.Context, taskRunID string, request AgentTurnRequest, observations []turnObservation, result completionGateResult) completionGateResult {
	unsettled := result.Message
	if isOnlyWhatTheReplyClaims := result.EvidenceKind == ""; isOnlyWhatTheReplyClaims {
		result = result.withChangeVerdict(agentTurnRunner.evaluateExpectedChanges(ctx, taskRunID, request, observations))
	}
	result.IsSatisfied = true
	if !result.AreChangesConfirmed && !result.IsChangeCheckUnmet {
		result.Unsettled = unsettled
	}
	return result
}

func timesSentBackOver(result completionGateResult, observations []turnObservation) int {
	count := 0
	for _, observation := range observations {
		if isSentBackByTheGate(observation) && gapKindOf(observation) == result.gapKind() && unmetChangeCount(observation.ChangeCheck) <= unmetChangeCount(result.ChangeCheck) {
			count++
		}
	}
	return count
}

func (result completionGateResult) gapKind() string {
	return firstNonEmptyString(result.EvidenceKind, result.PolicyCode)
}

func gapKindOf(observation turnObservation) string {
	return strings.TrimSpace(observation.PolicyCode)
}

func isSentBackByTheGate(observation turnObservation) bool {
	return observation.Action == "evidence_missing" || observation.Action == "policy" && observation.FailureStage() == completionGateStage
}

func unmetChangeCount(check *changeCheck) int {
	if check == nil {
		return 0
	}
	return len(check.Unmet)
}

func (result completionGateResult) leavesWorkUndone() bool {
	return result.Unsettled != "" || unmetChangeCount(result.ChangeCheck) > 0
}

func (agentTurnRunner *AgentTurnRunner) turnResultFor(completionGateResult completionGateResult, taskRunID string, reply string, attachments []toolcontract.FileAttachment, observations []turnObservation) AgentTurnResult {
	if completionGateResult.leavesWorkUndone() {
		return agentTurnRunner.unfinishedTurnResult(taskRunID, reply, attachments, observations)
	}
	return agentTurnRunner.finishedTurnResult(taskRunID, reply, attachments, observations)
}

func shouldAskBeforeFailing(state agentTaskState) bool {
	if _, hasFailureDebt := activeFailureDebt(state.Observations); hasFailureDebt || turnIsAlreadyWrappingUp(state) {
		return false
	}
	for _, observation := range state.Observations {
		if isSentBackByTheGate(observation) {
			return false
		}
	}
	return true
}

func (agentTurnRunner *AgentTurnRunner) askBeforeFailing(taskRunID string, stepID string, state *agentTaskState) {
	question := newFailureObservation(nextObservationIDForObservations(state.Observations), "policy", "", failWithoutBlockerQuestion, toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, completionGateStage)
	question.PolicyCode = policyCodeFailWithoutBlocker
	state.Observations = append(state.Observations, question)
	agentTurnRunner.appendEvent(taskRunID, completionGateEventName(question), marshalEventBody(question))
	agentTurnRunner.saveStep(taskRunID, stepID, agentcontract.TaskStatusCompleted, "fail", question.ContentText())
}
