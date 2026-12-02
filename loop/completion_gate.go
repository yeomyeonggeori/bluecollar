package loop

import (
	"context"
	"strings"
	"time"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type completionGateResult struct {
	IsSatisfied         bool
	Message             string
	EvidenceKind        string
	Attachments         []toolcontract.FileAttachment
	ValidityState       ValidityState
	SuggestedNextTools  []string
	IsChangeCheckUnmet  bool
	AreChangesConfirmed bool
	ChangeCheck         *changeCheck
	PolicyCode          string
}

func (result completionGateResult) leavesChangesUnmet() bool {
	return result.IsSatisfied && result.ChangeCheck != nil && len(result.ChangeCheck.Unmet) > 0
}

const policyCodeGoalNotClaimedSatisfied = "goal_not_claimed_satisfied"

const (
	evidenceKindExpectedResult   = "expected_result_missing"
	evidenceKindAttachment       = "attachment_missing"
	evidenceKindAttachmentValid  = "attachment_invalid"
	completionReplySchemaName    = "bluecollar_completion_reply"
	unmetChangesReplySchemaName  = "bluecollar_unmet_changes_reply"
	deliveryNotesReplySchemaName = "bluecollar_delivery_notes_reply"
	completionPersistenceTimeout = 5 * time.Second
)

func canDeliverBestEffortOnUnmetChanges(ctx context.Context, completionGateResult completionGateResult, reply string) bool {
	return completionGateResult.IsChangeCheckUnmet && ctx.Err() != nil && strings.TrimSpace(reply) != ""
}

func (agentTurnRunner *AgentTurnRunner) completeTaskRunBestEffort(ctx context.Context, taskRunID string, taskStepID string, stepAction string, request AgentTurnRequest, observations []turnObservation, completionGateResult completionGateResult, reply string) AgentTurnResult {
	detachedContext, cancelDetached := context.WithTimeout(context.WithoutCancel(ctx), completionPersistenceTimeout)
	defer cancelDetached()
	finalReply := agentTurnRunner.prepareFinishMessageForPlatform(detachedContext, request, reply)
	agentTurnRunner.saveStep(taskRunID, taskStepID, agentcontract.TaskStatusCompleted, stepAction, finalReply)
	result := agentTurnRunner.finishedTurnResult(taskRunID, finalReply, completionGateResult.Attachments)
	result.RecoveryActions = recoveryActionsFromObservations(observations)
	return result
}

func generateCompletionReply(ctx context.Context, chatCompleter model.ChatCompleter, request AgentTurnRequest, observations []turnObservation, carried []toolcontract.FileAttachment) (string, error) {
	response, errorValue := chatCompleter.GenerateChatCompletion(ctx, model.ChatCompletionRequest{
		SchemaName: completionReplySchemaName,
		Messages: []model.ChatCompletionMessage{{
			Role:    "user",
			Content: buildCompletionReplyPrompt(request, observations, carried),
		}},
	})
	if errorValue != nil {
		return "", errorValue
	}
	return model.ChatCompletionText(response)
}

func buildCompletionReplyPrompt(request AgentTurnRequest, observations []turnObservation, carried []toolcontract.FileAttachment) string {
	return strings.Join([]string{
		"Write the final user-facing reply for a request whose required result is complete.",
		responseLanguageInstruction(request.ResponseLanguage),
		"State only what the successful evidence proves. Do not mention prompts or runtime details.",
		agentcontract.PeopleReadWhatTheyRecognize,
		"Original request:\n" + completionReplyOriginalRequest(request),
		"Successful evidence:\n" + buildLimitObservationSummary(successfulToolObservations(observations)),
		completionReplyFilesFact(carried),
	}, "\n\n")
}

func completionReplyFilesFact(carried []toolcontract.FileAttachment) string {
	filenames := failureReportAttachmentFilenames(carried)
	if len(filenames) == 0 {
		return "Files this reply carries: none. Do not say a file is attached."
	}
	return "Files this reply carries: " + strings.Join(filenames, ", ") + ". Say a file is attached only for these."
}

func completionReplyOriginalRequest(request AgentTurnRequest) string {
	return firstNonEmptyString(request.ActiveGoal.OriginalInstruction, request.Prompt)
}

func appendObservationAttachments(attachments []toolcontract.FileAttachment, observation turnObservation) []toolcontract.FileAttachment {
	if observation.Failed() || observation.Tool == "browser_screenshot" {
		return attachments
	}
	return appendUniqueAttachments(attachments, observation.Attachments)
}

func hasAttachmentDevicePath(attachments []toolcontract.FileAttachment, devicePath string) bool {
	normalizedDevicePath := strings.TrimSpace(devicePath)
	for _, attachment := range attachments {
		if strings.TrimSpace(attachment.DevicePath) == normalizedDevicePath {
			return true
		}
	}
	return false
}

func validateCompletionFacts(request AgentTurnRequest, observations []turnObservation, deliveredPaths []string, actionDocument turnActionDocument) completionGateResult {
	if result := validateFinishClaim(actionDocument, observations); !result.IsSatisfied {
		return result
	}
	attachments := undeliveredStagedAttachments(observations, deliveredPaths)
	if failedDelivery, isUndelivered := undeliveredFailedDelivery(observations); isUndelivered {
		return completionGateResult{Message: undeliveredFailedDeliveryMessage(failedDelivery), EvidenceKind: evidenceKindAttachment}
	}
	if message := missingObservedURLInReply(request.ToolSet, observations, finishActionMessage(actionDocument)); message != "" {
		return completionGateResult{Message: message, EvidenceKind: evidenceKindExpectedResult}
	}
	result := completionGateResult{IsSatisfied: true, Attachments: attachments}
	result.ValidityState = buildAttachmentValidityState(request.WorkspaceRootPath, attachments)
	if !result.ValidityState.Passed {
		result.IsSatisfied = false
		result.Message = validityFailureMessage(result.ValidityState)
		result.EvidenceKind = evidenceKindAttachmentValid
		result.Attachments = nil
	}
	return result
}

func undeliveredFailedDelivery(observations []turnObservation) (turnObservation, bool) {
	var failedDelivery turnObservation
	isUndelivered := false
	for _, observation := range observations {
		if !toolexposure.IsArtifactDeliveryTool(observation.Tool) {
			continue
		}
		isUndelivered = observation.Failed()
		failedDelivery = observation
	}
	return failedDelivery, isUndelivered
}

func undeliveredFailedDeliveryMessage(failedDelivery turnObservation) string {
	return "File delivery " + strings.TrimSpace(failedDelivery.ObservationID) + " failed (" + truncateForLedger(failedDelivery.ContentText(), 400) +
		") and no file has been delivered since, so the person has not received it. Deliver the file from a path that exists, or use fail to say why it cannot be delivered."
}

func validateFinishClaim(actionDocument turnActionDocument, observations []turnObservation) completionGateResult {
	if actionDocument.GoalSatisfied == nil || !*actionDocument.GoalSatisfied {
		return completionGateResult{Message: "a final reply requires goalSatisfied=true", PolicyCode: policyCodeGoalNotClaimedSatisfied}
	}
	if strings.TrimSpace(actionDocument.GoalStatus) != "" && strings.TrimSpace(actionDocument.GoalStatus) != "satisfied" {
		return completionGateResult{Message: "a final reply requires goalStatus=satisfied"}
	}
	if actionDocument.HasRemainingWork {
		return completionGateResult{Message: "a final reply requires hasRemainingWork=false; recover the work or use fail"}
	}
	failureDebt, hasFailureDebt := activeFailureDebt(observations)
	if !hasFailureDebt {
		return completionGateResult{IsSatisfied: true}
	}
	if !isRecoveredFailureDebtResolution(actionDocument.FailureResolution) {
		return completionGateResult{Message: "a tool failure is still outstanding, so a final reply requires failureResolution to be recovered_with_success or no_tool_fallback; when the request could not be done, use fail"}
	}
	if strings.TrimSpace(actionDocument.FailureResolution) == failureResolutionRecoveredWithSuccess && !anyCallSucceededAfter(observations, failureDebt.LatestFailure.ObservationID) {
		return completionGateResult{Message: "failureResolution is recovered_with_success, but no call has succeeded since " + failureDebt.LatestFailure.ObservationID + " failed; recover it first, use no_tool_fallback when the reply needs no tool, or use fail"}
	}
	return completionGateResult{IsSatisfied: true}
}

func contractReducedToCallableTools(toolSet *toolcontract.ToolSet, contract OutcomeContract) OutcomeContract {
	contract.RequiredEvidenceTools = callableToolNames(toolSet, contract.RequiredEvidenceTools)
	anyOfGroups := [][]string{}
	for _, toolNames := range contract.RequiredEvidenceAnyOf {
		if callable := callableToolNames(toolSet, toolNames); len(callable) > 0 {
			anyOfGroups = append(anyOfGroups, callable)
		}
	}
	contract.RequiredEvidenceAnyOf = anyOfGroups
	if isToolCallable(toolSet, toolcontract.FileDeliverToolName) {
		return contract
	}
	if contract.ArtifactRequirement == ArtifactRequirementRequired {
		contract.ArtifactRequirement = ArtifactRequirementPreferred
	}
	contract.RequiredAttachmentSuffixes = nil
	contract.ExpectedResults = expectedResultsWithFilesNoLongerRequired(contract.ExpectedResults)
	return contract
}

func expectedResultsWithFilesNoLongerRequired(expectedResults []ExpectedResult) []ExpectedResult {
	relaxed := make([]ExpectedResult, 0, len(expectedResults))
	for _, expectedResult := range expectedResults {
		if expectedResult.Type == ExpectedResultTypeFile {
			expectedResult.Required = false
		}
		relaxed = append(relaxed, expectedResult)
	}
	return relaxed
}

func callableToolNames(toolSet *toolcontract.ToolSet, toolNames []string) []string {
	callable := []string{}
	for _, toolName := range toolNames {
		if isToolCallable(toolSet, toolName) {
			callable = append(callable, toolName)
		}
	}
	return callable
}

func isToolCallable(toolSet *toolcontract.ToolSet, toolName string) bool {
	if toolSet == nil {
		return true
	}
	return toolSet.IsRegistered(strings.TrimSpace(toolName))
}

func expectedResultRequiresFileAttachment(contract OutcomeContract) bool {
	if strings.TrimSpace(contract.ArtifactRequirement) == ArtifactRequirementRequired {
		return true
	}
	if len(contract.RequiredAttachmentSuffixes) > 0 {
		return true
	}
	for _, result := range normalizeExpectedResults(contract.ExpectedResults) {
		if result.Required && result.Type == ExpectedResultTypeFile {
			return true
		}
	}
	return false
}

func externalSendCompletionEvidenceRequired(request AgentTurnRequest) bool {
	return contractRequiresSendTool(request.ToolSet, request.OutcomeContract) ||
		sendToolNamesContain(request.ToolSet, request.RequiredEvidenceTools)
}

func sendToolNamesContain(toolSet *toolcontract.ToolSet, toolNames []string) bool {
	for _, toolName := range toolNames {
		if isSendEvidenceTool(toolSet, toolName) {
			return true
		}
	}
	return false
}

func requiredSendToolNamesForRequest(request AgentTurnRequest) []string {
	toolNames := sendEvidenceToolsFromValues(request.ToolSet, request.RequiredEvidenceTools)
	if len(toolNames) > 0 {
		return toolNames
	}
	toolNames = sendEvidenceToolsFromValues(request.ToolSet, outcomeContractRequiredToolNames(request.OutcomeContract))
	if len(toolNames) > 0 {
		return toolNames
	}
	toolNames = sendEvidenceToolsFromValues(request.ToolSet, request.OutcomeContract.SelectedEvidenceHints)
	if len(toolNames) > 0 {
		return toolNames
	}
	toolNames = singleAvailableSendEvidenceTool(request.ToolSet)
	if len(toolNames) > 0 {
		return toolNames
	}
	return []string{"message_send"}
}

func completionGateObservation(index int, result completionGateResult, toolSet *toolcontract.ToolSet, priorObservations []turnObservation) turnObservation {
	message := strings.TrimSpace(result.Message)
	evidenceKind := strings.TrimSpace(result.EvidenceKind)
	if evidenceKind == "" {
		policyObservation := newFailureObservation(nextObservationID(index), "policy", "", message, toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "completion_gate")
		policyObservation.PolicyCode = strings.TrimSpace(result.PolicyCode)
		return policyObservation
	}
	content := evidenceMissingGuidance(evidenceKind, message) + observedRealityStatement(toolSet, priorObservations)
	observation := newFailureObservation(nextObservationID(index), "evidence_missing", "", message, toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, evidenceKind)
	observation = withObservationContent(observation, content)
	observation.Summary = content
	observation.PolicyCode = evidenceKind
	observation.RelatedPaths = invalidValidityPaths(result.ValidityState)
	observation.ChangeCheck = result.ChangeCheck
	observation.Failure.Retryable = true
	observation.Failure.SafeRetry = true
	return observation
}

func observedRealityStatement(toolSet *toolcontract.ToolSet, observations []turnObservation) string {
	successfulToolCount := 0
	recordedEffects := []string{}
	for _, observation := range observations {
		if observation.Failed() || strings.TrimSpace(observation.Tool) == "" {
			continue
		}
		successfulToolCount++
		if isSideEffectObservation(toolSet, observation) {
			recordedEffects = appendUniqueStrings(recordedEffects, observation.ObservationID+" "+strings.TrimSpace(observation.Tool))
		}
	}
	if successfulToolCount == 0 {
		return " Recorded reality: this task has ZERO successful tool observations. The requested outcome is not verified. Failed calls may have changed state before reporting an error. Inspect current state before repeating a write, or report the blocker and uncertainty if verification is unavailable."
	}
	if len(recordedEffects) == 0 {
		return ""
	}
	return " Recorded reality: these calls already changed something and are not undone by this refusal: " +
		strings.Join(recordedEffects, ", ") +
		". Repeating one of them makes the change twice."
}

func invalidValidityPaths(state ValidityState) []string {
	paths := []string{}
	for _, artifact := range state.InvalidArtifacts {
		paths = appendUniqueStrings(paths, artifact.RelativePath, artifact.Filename)
	}
	return paths
}

func withCompletionGateRecoveryPacket(observation turnObservation, result completionGateResult) turnObservation {
	if strings.TrimSpace(result.Message) == "" && len(result.SuggestedNextTools) == 0 {
		return observation
	}
	observation.RecoveryPacket = &RecoveryPacket{
		WhatFailed:       "Expected task result is not satisfied yet.",
		WhyLikely:        result.Message,
		FailureClass:     failureClassUnknown,
		RetryPolicy:      retryPolicyAfterPrecondition,
		AllowedTools:     appendUniqueStrings(result.SuggestedNextTools),
		EvidenceNeeded:   expectedResultRecoveryEvidence(result),
		MustDoNext:       []string{"Produce or inspect the missing expected result, then try a final reply again."},
		ForbiddenRepeats: nil,
	}
	return observation
}

func expectedResultRecoveryEvidence(result completionGateResult) []string {
	return []string{result.Message}
}

func completionGateEventName(observation turnObservation) string {
	if observation.Action == "evidence_missing" {
		return agentcontract.TaskEventAgentEvidenceMissing
	}
	return agentcontract.TaskEventAgentCompletionRequired
}

func evidenceMissingGuidance(evidenceKind string, message string) string {
	switch evidenceKind {
	case "expected_result_missing":
		return "The Task expected result is not complete yet. Produce or inspect the missing result, then send the final reply again. " + message
	case "attachment_missing":
		return "The final reply needs an attached artifact before completion. Find or create the artifact, then name its path in the final reply's attachments. " + message
	case "attachment_invalid":
		return "The final reply needs valid attachment evidence. Recheck the artifact path and required suffix, then attach a valid file. " + message
	default:
		return message
	}
}

func undeliveredStagedAttachments(observations []turnObservation, deliveredPaths []string) []toolcontract.FileAttachment {
	staged := []toolcontract.FileAttachment{}
	for _, observation := range observations {
		if observation.Failed() || !toolexposure.IsArtifactDeliveryTool(observation.Tool) {
			continue
		}
		for _, attachment := range observation.Attachments {
			staged = withLatestVersion(staged, attachment)
		}
	}
	return attachmentsNotYetDelivered(staged, deliveredPaths)
}

func withLatestVersion(staged []toolcontract.FileAttachment, attachment toolcontract.FileAttachment) []toolcontract.FileAttachment {
	devicePath := strings.TrimSpace(attachment.DevicePath)
	if devicePath == "" {
		return staged
	}
	for index, existing := range staged {
		if strings.TrimSpace(existing.DevicePath) == devicePath {
			staged[index] = attachment
			return staged
		}
	}
	return append(staged, attachment)
}

func observationActionCounts(observations []turnObservation) map[string]int {
	counts := map[string]int{}
	for _, observation := range observations {
		action := strings.TrimSpace(observation.Action)
		if action == "" {
			action = "unknown"
		}
		counts[action]++
	}
	return counts
}

func observationToolCounts(observations []turnObservation) map[string]int {
	counts := map[string]int{}
	for _, observation := range observations {
		toolName := strings.TrimSpace(observation.Tool)
		if toolName == "" {
			continue
		}
		counts[toolName]++
	}
	return counts
}

func appendUniqueAttachments(attachments []toolcontract.FileAttachment, candidates []toolcontract.FileAttachment) []toolcontract.FileAttachment {
	nextAttachments := append([]toolcontract.FileAttachment{}, attachments...)
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate.DevicePath) == "" || hasAttachmentDevicePath(nextAttachments, candidate.DevicePath) {
			continue
		}
		nextAttachments = append(nextAttachments, candidate)
	}
	return nextAttachments
}
