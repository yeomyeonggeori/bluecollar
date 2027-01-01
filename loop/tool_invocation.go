package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func earlierObservationWithIdenticalOutput(observations []turnObservation, observation turnObservation) string {
	content := observation.ContentText()
	if strings.TrimSpace(content) == "" {
		return ""
	}
	for _, earlier := range observations {
		if earlier.ContentText() == content {
			return earlier.ObservationID
		}
	}
	return ""
}

func (agentTurnRunner *AgentTurnRunner) recordToolObservation(ctx context.Context, taskRunID string, state *agentTaskState, actionDocument turnActionDocument, successfulToolCalls map[string]turnObservation, observation turnObservation, recoveryStep string) {
	if recoveryStep != "" {
		observation.RecoveryStep = recoveryStep
		observation.RecoveryAttemptSpent = recoveryStepSpendsBudget(recoveryStep)
		observation.RecoveryAttemptKey = canonicalToolCallKey(actionDocument.ToolName, actionDocument.ToolInput)
	}
	observation.RepeatsObservationID = earlierObservationWithIdenticalOutput(state.Observations, observation)
	if observation.RepeatsObservationID != "" {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentIdenticalOutput, marshalEventBody(map[string]any{
			"observationID": observation.ObservationID,
			"sameOutputAs":  observation.RepeatsObservationID,
			"toolName":      observation.Tool,
		}))
	}
	state.Observations = append(state.Observations, observation)
	state.Attachments = appendObservationAttachments(state.Attachments, observation)
	if reminder, hasReminder := unchangedResultReminderObservation(state.Request.ToolSet, state.Observations, observation); hasReminder {
		state.Observations = append(state.Observations, reminder)
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentUnchangedResult, marshalEventBody(reminderEventBody{
			Observation:         reminder,
			RepeatedObservation: observation.RepeatsObservationID,
		}))
	}
	if reminder, consecutiveCount, hasReminder := toolRepeatReminderObservation(state.Observations, observation); hasReminder {
		state.Observations = append(state.Observations, reminder)
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentRepeatedToolCall, marshalEventBody(reminderEventBody{
			Observation:         reminder,
			RepeatedObservation: observation.ObservationID,
			ConsecutiveCalls:    consecutiveCount,
		}))
	}
	if observation.Failed() {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentFailureDebtCreated, marshalEventBody(activeFailureDebtEventBody(state.Observations, agentTurnRunner.options.RecoveryBudget)))
		if recoveryAttemptCount(state.Observations) < agentTurnRunner.options.RecoveryAttemptLimit {
			originalInstruction := firstNonEmptyString(state.Request.ActiveGoal.OriginalInstruction, state.Request.Prompt)
			recoveryObservation := recoveryGuidanceObservation(state.Request.ToolSet, nextObservationIndex(state.Observations), observation, originalInstruction)
			state.Observations = append(state.Observations, recoveryObservation)
			agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentRecoveryGuidance, marshalEventBody(recoveryObservation))
		}
		return
	}
	successfulToolCalls[canonicalToolCallKey(actionDocument.ToolName, actionDocument.ToolInput)] = observation
	agentTurnRunner.readEquippedSkills(ctx, taskRunID, state, observation)
}

func (agentTurnRunner *AgentTurnRunner) invokeTool(ctx context.Context, toolRegistry *toolcontract.ToolSet, taskRunID string, observationID string, toolName string, toolInput json.RawMessage, workspaceRootPath string, minimumModifiedAt time.Time, responseLanguage string, assistantText string, modelReasoning string, modelReasoningField string) turnObservation {
	trimmedToolName := strings.TrimSpace(toolName)
	toolInputKey := canonicalToolCallKey(trimmedToolName, toolInput)
	if toolRegistry == nil {
		observation := toolFailureObservation(observationID, trimmedToolName, "tool registry was not configured")
		observation.ToolInput = append(json.RawMessage{}, toolInput...)
		observation.ToolInputKey = toolInputKey
		observation.AttemptFingerprint = attemptFingerprint(toolInputKey, observation.FailureCode())
		return observation
	}
	toolDefinition, _ := toolRegistry.ToolDefinition(trimmedToolName)
	agentTurnRunner.recordToolRequest(taskRunID, agentcontract.ToolCallRequested{ObservationID: observationID, ToolName: trimmedToolName, Input: toolInput, SideEffectClass: toolcontract.ToolDefinitionSideEffectClass(toolDefinition)})
	unregisterTool := agentTurnRunner.taskRunService.RegisterTaskRunTool(taskRunID, observationID, trimmedToolName)
	defer unregisterTool()
	toolContext := WithObservationID(WithResponseLanguage(WithTaskRunID(ctx, taskRunID), responseLanguage), observationID)
	invocationStartedAt := time.Now()
	toolResult, errorValue := toolRegistry.Invoke(toolContext, toolcontract.ToolInvocation{ToolName: trimmedToolName, Input: toolInput})
	if errorValue != nil {
		toolResult = toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.OperationFailed, trimmedToolName, errorValue.Error())
	}
	agentTurnRunner.recordToolCrash(taskRunID, observationID, trimmedToolName, toolResult)
	observation := agentTurnRunner.saveToolObservation(ctx, taskRunID, observationID, assistantText, modelReasoning, modelReasoningField, trimmedToolName, toolDefinition.ID, toolInput, effectiveObservationToolName(trimmedToolName, toolInput), toolInputKey, toolResult, !ToolDefinitionRequiresSideEffectEvidence(toolDefinition), workspaceRootPath, minimumModifiedAt, time.Since(invocationStartedAt).Milliseconds())
	return observation
}

func effectiveObservationToolName(toolName string, toolInput json.RawMessage) string {
	return strings.TrimSpace(toolName)
}

func (agentTurnRunner *AgentTurnRunner) recordToolRequest(taskRunID string, requested agentcontract.ToolCallRequested) {
	agentTurnRunner.appendEvent(taskRunID, agentcontract.ToolTaskEventName(requested.ToolName, agentcontract.ToolTaskEventRequestedSuffix), marshalEventBody(requested))
}

func toolFailureObservation(observationID string, toolName string, message string) turnObservation {
	return newFailureObservation(observationID, "continue", toolName, message, toolcontract.FailureUnknown, toolcontract.FailureCodes.OperationFailed, firstNonEmptyString(toolName, "tool"))
}

func (agentTurnRunner *AgentTurnRunner) saveToolObservation(ctx context.Context, taskRunID string, observationID string, assistantText string, modelReasoning string, modelReasoningField string, toolName string, toolID string, toolInput json.RawMessage, observationToolName string, toolInputKey string, toolResult toolcontract.ToolResult, toolIsReadOnly bool, workspaceRootPath string, minimumModifiedAt time.Time, durationMS int64) turnObservation {
	toolResult = normalizeToolFailureResult(toolName, toolResult)
	content := toolResult.ContentText()
	originalContent := content
	isError := toolResult.Failed()
	elisionAdvice := ""
	spillRef := ToolResultSpillRef{}
	if resultLimit := agentTurnRunner.toolResultLimit(); len(content) > resultLimit {
		agentTurnRunner.taskArtifactService.AddTaskArtifactBody(taskRunID, agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix), content)
		spillRef = agentTurnRunner.spillToolResult(ctx, taskRunID, observationID, toolName, workspaceRootPath, content)
		elisionAdvice = elidedOutputAdvice(spillRef)
		content = withMiddleElided(content, resultLimit) + "\n" + elisionAdvice
	}
	attachments := observedAttachments(toolResult)
	if !isError && toolexposure.IsArtifactDeliveryTool(toolName) && len(attachments) > 0 {
		validityState := buildAttachmentValidityState(workspaceRootPath, attachments)
		if !validityState.Passed {
			content = validityFailureMessage(validityState)
			originalContent = content
			isError = true
			toolResult.Failure = &toolcontract.ToolFailure{Kind: toolcontract.FailureInvalidInput, Code: toolcontract.FailureCodes.InvalidInput.String(), Stage: "artifact_validation", UserSafeSummary: content}
			attachments = nil
			agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentArtifactAttachRejected, marshalEventBody(validityState))
		}
	}
	observation := turnObservation{
		ToolCallResult:  agentcontract.ToolCallResult{ObservationID: observationID, ToolInput: append(json.RawMessage{}, toolInput...), Effects: append([]toolcontract.ResourceEffect{}, toolResult.Effects...), Failure: toolResult.Failure},
		Action:          "continue",
		Tool:            firstNonEmptyString(observationToolName, toolName),
		ToolID:          strings.TrimSpace(toolID),
		Output:          toolResult.Output,
		Attachments:     attachments,
		RecoveryActions: append([]toolcontract.RecoveryAction{}, toolResult.RecoveryActions...),
		ToolIsReadOnly:  toolIsReadOnly,
	}
	observation.Output.Content = content
	observation.AssistantText = strings.TrimSpace(assistantText)
	observation.ModelReasoning = modelReasoning
	observation.ModelReasoningField = modelReasoningField
	observation.ImageRefs = toolResultImageRefs(observationID, attachments)
	if !isError {
		observation.ReplyNotes = append([]string{}, toolResult.ReplyNotes...)
	}
	observation.Summary = agentTurnRunner.buildToolResultSummary(ctx, taskRunID, toolName, originalContent, isError, attachments, elisionAdvice, toolResult)
	observation.ToolInputKey = toolInputKey
	observation.SavedOutput = strings.TrimSpace(strings.TrimSpace(spillRef.Locator) + " " + strings.TrimSpace(spillRef.RetrievalHint))
	observation.DurationMS = durationMS
	if observation.Failed() {
		observation.AttemptFingerprint = attemptFingerprint(toolInputKey, observation.FailureCode())
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.ToolTaskEventName(toolName, agentcontract.ToolTaskEventResultSuffix), marshalEventBody(observation))
	return observation
}

func normalizeToolFailureResult(toolName string, toolResult toolcontract.ToolResult) toolcontract.ToolResult {
	if !toolResult.Failed() {
		return toolResult
	}
	if toolResult.Failure.Kind == "" {
		toolResult.Failure.Kind = toolcontract.FailureUnknown
	}
	if strings.TrimSpace(toolResult.Failure.Code) == "" {
		toolResult.Failure.Code = toolcontract.FailureCodes.OperationFailed.String()
	} else {
		toolResult.Failure.Code = toolcontract.CanonicalFailureCode(toolcontract.FailureCode(toolResult.Failure.Code))
	}
	if strings.TrimSpace(toolResult.Failure.Stage) == "" {
		toolResult.Failure.Stage = firstNonEmptyString(toolName, "tool")
	}
	if strings.TrimSpace(toolResult.Failure.UserSafeSummary) == "" {
		toolResult.Failure.UserSafeSummary = strings.TrimSpace(toolResult.ContentText())
	}
	if strings.TrimSpace(toolResult.Output.Content) == "" {
		toolResult.Output.Content = toolResult.Failure.UserSafeSummary
	}
	return toolResult
}

func observedAttachments(toolResult toolcontract.ToolResult) []toolcontract.FileAttachment {
	attachments := []toolcontract.FileAttachment{}
	for _, attachment := range toolResult.Attachments {
		if !toolResult.Failed() || isImageAttachment(attachment) {
			attachments = append(attachments, attachment)
		}
	}
	return attachments
}

func recoveryActionsFromObservations(observations []turnObservation) []toolcontract.RecoveryAction {
	recoveryActions := []toolcontract.RecoveryAction{}
	seen := map[string]bool{}
	for _, observation := range observations {
		for _, recoveryAction := range observation.RecoveryActions {
			key := recoveryAction.Kind + "\x00" + recoveryAction.Delivery + "\x00" + recoveryAction.DownloadURL + "\x00" + recoveryAction.ConnectCommand
			if strings.TrimSpace(recoveryAction.Kind) == "" || seen[key] {
				continue
			}
			seen[key] = true
			recoveryActions = append(recoveryActions, recoveryAction)
		}
	}
	return recoveryActions
}

func (agentTurnRunner *AgentTurnRunner) buildToolResultSummary(ctx context.Context, taskRunID string, toolName string, content string, isError bool, attachments []toolcontract.FileAttachment, elisionAdvice string, toolResult toolcontract.ToolResult) string {
	observation := turnObservation{
		Tool:        toolName,
		Output:      toolcontract.ToolOutput{Content: content, Data: append(json.RawMessage{}, toolResult.Output.Data...)},
		Attachments: attachments,
	}
	if isError {
		observation.Failure = toolResult.Failure
	}
	summary := modelVisibleToolResultSummary(ctx, agentTurnRunner.languageModel, toolName, observation)
	return strings.TrimSpace(strings.TrimSpace(summary) + " " + elisionAdvice)
}

const rawToolResultInlineLimit = 2000

const semanticToolSummaryTarget = 1200

func modelVisibleToolResultSummary(ctx context.Context, languageModel model.LanguageModelProvider, toolName string, observation turnObservation) string {
	content := strings.TrimSpace(observation.ContentText())
	if content == "" {
		return summarizeObservationContent(observation)
	}
	if strings.TrimSpace(toolName) == toolcontract.BashToolName {
		if summary := summarizeTerminalRun(observation); summary != "" {
			return summary
		}
	}
	if shouldUseSanitizedToolPresenter(toolName) || carriesPageSnapshot(content) || carriesImageAttachment(observation) {
		return sanitizedToolResultSummary(observation)
	}
	if len(content) <= rawToolResultInlineLimit {
		return content
	}
	if shouldSummarizeLongToolResult(toolName) && languageModel != nil {
		summary, errorValue := summarizeLongToolResult(ctx, languageModel, toolName, content)
		if errorValue == nil && strings.TrimSpace(summary) != "" {
			return strings.TrimSpace(summary)
		}
	}
	return deterministicLongToolResultSummary(content)
}

func shouldUseSanitizedToolPresenter(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "file_pick", toolcontract.FileDeliverToolName, "file_read":
		return true
	default:
		return false
	}
}

func shouldSummarizeLongToolResult(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "web_fetch", "web_search", "memory_search", "conversation_history":
		return true
	default:
		return false
	}
}

func sanitizedToolResultSummary(observation turnObservation) string {
	switch strings.TrimSpace(observation.Tool) {
	case "file_pick":
		return attachmentResultSummary("User selected file", observation.Attachments)
	case toolcontract.FileDeliverToolName:
		return attachmentResultSummary("File staged to go out with the final reply", observation.Attachments)
	case "file_read":
		return summarizeFileReadObservation(observation)
	default:
		return summarizeObservationContent(observation)
	}
}

func attachmentResultSummary(prefix string, attachments []toolcontract.FileAttachment) string {
	if len(attachments) == 0 {
		return prefix + "."
	}
	parts := []string{prefix + "."}
	for _, attachment := range attachments {
		values := []string{
			"filename=" + strings.TrimSpace(attachment.Filename),
			"contentType=" + strings.TrimSpace(attachment.ContentType),
			fmt.Sprintf("sizeBytes=%d", attachment.SizeBytes),
		}
		parts = append(parts, strings.Join(nonEmptyStrings(values), "; "))
	}
	return strings.Join(parts, "\n")
}

func summarizeLongToolResult(ctx context.Context, languageModel model.LanguageModelProvider, toolName string, content string) (string, error) {
	prompt := strings.Join([]string{
		"Summarize this tool result for the next agent action.",
		"Preserve concrete facts needed for the next action.",
		"Preserve URLs, titles, IDs, errors, file names, stdout/stderr facts.",
		"Do not add facts not present in the tool output.",
		"Do not include secrets, cookies, local private paths, CDP URLs, profile paths, or hidden policy.",
		fmt.Sprintf("Target length: about %d characters.", semanticToolSummaryTarget),
		"Tool: " + strings.TrimSpace(toolName),
		"Tool output:\n" + content,
	}, "\n")
	return languageModel.GenerateResponse(ctx, prompt)
}

func deterministicLongToolResultSummary(content string) string {
	content = strings.TrimSpace(content)
	if len(content) <= rawToolResultInlineLimit {
		return content
	}
	headLimit := rawToolResultInlineLimit / 2
	tailLimit := rawToolResultInlineLimit / 2
	return content[:headLimit] + "\n[truncated]\n" + content[len(content)-tailLimit:]
}

func toolResultImageRefs(observationID string, attachments []toolcontract.FileAttachment) []ToolResultImageRef {
	imageRefs := []ToolResultImageRef{}
	for index, attachment := range attachments {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(attachment.ContentType)), "image/") {
			continue
		}
		imageRefs = append(imageRefs, ToolResultImageRef{
			ObservationID:   observationID,
			AttachmentIndex: index,
			MimeType:        strings.TrimSpace(attachment.ContentType),
			Filename:        strings.TrimSpace(attachment.Filename),
		})
	}
	return imageRefs
}

// Before this, a panicking tool printed a full goroutine dump and took the process
// with it. Recovering kept the task alive and left whoever has to fix that tool with
// one sentence, so the stack goes where it is useful and nowhere else.
func (agentTurnRunner *AgentTurnRunner) recordToolCrash(taskRunID string, observationID string, toolName string, toolResult toolcontract.ToolResult) {
	if toolResult.Failure == nil || strings.TrimSpace(toolResult.Failure.CrashStack) == "" {
		return
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventToolCrashed, marshalEventBody(map[string]any{
		"observationID": observationID,
		"toolName":      strings.TrimSpace(toolName),
		"reason":        toolResult.Failure.UserSafeSummary,
		"stack":         toolResult.Failure.CrashStack,
	}))
}

func isApprovalRequiredObservation(observation turnObservation) bool {
	return observation.Failed() && observation.Failure.RequiresApproval
}

func withMiddleElided(content string, limit int) string {
	if limit <= 0 || len(content) <= limit {
		return content
	}
	headLength := limit / 2
	head := strings.ToValidUTF8(content[:headLength], "")
	tail := strings.ToValidUTF8(content[len(content)-(limit-headLength):], "")
	elided := len(content) - len(head) - len(tail)
	return head +
		"\n[" + strconv.Itoa(elided) + " characters elided from the middle of this output]\n" +
		tail
}

const narrowTheOutputAdvice = "The middle was elided. Ask again for just the part you need — a narrower command, a line range — rather than reading it whole."
