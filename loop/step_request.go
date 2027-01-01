package loop

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func (agentTurnRunner *AgentTurnRunner) requestForStep(ctx context.Context, request AgentTurnRequest, state *agentTaskState) AgentTurnRequest {
	plannedRequest := requestWithStepWorkingSetTools(request, *state)
	elapsed := agentTurnRunner.turnElapsed(ctx, request.EffortStartedAt)
	pressureStage := limitPressureStageFor(state.IterationCount, state.ToolCallCount, elapsed, agentTurnRunner.reachableLimits(*state))
	stepKey := stepToolExposureKey(plannedRequest, *state)
	if state.StepExposure.Key != stepKey {
		state.StepExposure = stepToolExposureFor(plannedRequest, *state, stepKey)
	}
	iterationRequest := plannedRequest
	iterationRequest.ToolSet = state.StepExposure.ToolSet
	iterationRequest.ToolExposure = state.StepExposure.Exposure
	if len(state.PendingBatchedActions) > 0 {
		iterationRequest.ToolSet, iterationRequest.ToolExposure = pendingBatchedToolExposure(plannedRequest.ToolSet, *state)
	}
	if deliveryToolNames := wrapUpDeliveryToolNames(plannedRequest); pressureStage == limitPressureStageNarrowPalette && len(state.PendingBatchedActions) == 0 && len(deliveryToolNames) > 0 {
		iterationRequest.ToolSet = iterationRequest.ToolSet.WithRegisteredToolNamesLimitedTo(deliveryToolNames)
	}
	iterationRequest.StepBudgetContext = agentTurnRunner.stepBudgetContextWithMeter(*state, elapsed)
	iterationRequest.RestrictActionToTerminalOnly = state.ShouldRestrictNextActionToTerminal
	if state.StartingToolNames == nil {
		state.StartingToolNames = listedToolNames(iterationRequest.ToolSet)
	}
	return iterationRequest
}

func pendingBatchedToolExposure(toolSet *toolcontract.ToolSet, state agentTaskState) (*toolcontract.ToolSet, ToolExposureEvent) {
	exposedToolNames := []string{}
	for _, toolName := range state.PendingBatchedToolNames {
		if toolSet.CanExpose(toolName) {
			exposedToolNames = appendUniqueStrings(exposedToolNames, toolName)
		}
	}
	exposure := state.PendingBatchedToolExposure
	exposure.ExposedToolIDs = append([]string{}, exposedToolNames...)
	if len(exposedToolNames) == 0 {
		return toolSet.WithRegisteredToolNamesLimitedTo(nil), exposure
	}
	return toolSet.WithAllowedToolNames(exposedToolNames), exposure
}

func stepToolExposureKey(plannedRequest AgentTurnRequest, state agentTaskState) string {
	return strings.Join([]string{
		strings.Join(sortedStrings(plannedRequest.PinnedToolNames), ","),
		strings.Join(selectedSkillNameList(plannedRequest.SkillDecisions), ","),
		strings.Join(sortedStrings(activeRecoveryToolNames(state.Observations)), ","),
		strings.Join(sortedStrings(calledToolNames(state.Observations)), ","),
	}, "\x00")
}

func stepToolExposureFor(plannedRequest AgentTurnRequest, state agentTaskState, stepKey string) stepToolExposure {
	describedToolSet, exposureEvent := toolSetForAgentTurn(
		plannedRequest.ToolSet,
		instructionBundleFromTurnRequest(plannedRequest),
		agentRequestFromTurnRequest(plannedRequest),
		plannedRequest.OutcomeContract,
		state.StartingToolNames,
		state.Observations,
	)
	return stepToolExposure{Key: stepKey, ToolSet: describedToolSet, Exposure: exposureEvent}
}

func sortedStrings(values []string) []string {
	sorted := append([]string{}, values...)
	sort.Strings(sorted)
	return sorted
}

func wrapUpDeliveryToolNames(request AgentTurnRequest) []string {
	toolNames := []string{}
	if expectedResultRequiresFileAttachment(request.OutcomeContract) {
		toolNames = appendUniqueStrings(toolNames, availableFileDeliveryToolNames(request)...)
	}
	return toolNames
}

func (agentTurnRunner *AgentTurnRunner) stepBudgetContext(state agentTaskState) string {
	return agentTurnRunner.stepBudgetContextWithMeter(state, 0)
}

func (agentTurnRunner *AgentTurnRunner) stepBudgetContextWithMeter(state agentTaskState, elapsed time.Duration) string {
	limits := agentTurnRunner.reachableLimits(state)
	maxToolCallCount := limits.MaxToolCallCount
	remainingToolCallCount := maxToolCallCount - state.ToolCallCount
	if remainingToolCallCount < 0 {
		remainingToolCallCount = 0
	}
	maxIterationCount := limits.MaxIterationCount
	remainingIterationCount := maxIterationCount - state.IterationCount
	if remainingIterationCount < 0 {
		remainingIterationCount = 0
	}
	lines := []string{
		"Step budget:",
		fmt.Sprintf("Tool calls: %d/%d used, %d remaining.", state.ToolCallCount, maxToolCallCount, remainingToolCallCount),
		fmt.Sprintf("Steps: %d/%d used, %d remaining.", state.IterationCount, maxIterationCount, remainingIterationCount),
	}
	if meterLine := runtimeMeterLine(state, agentTurnRunner.promptTokensInUse, limits, elapsed); meterLine != "" {
		lines = append(lines, meterLine)
	}
	lines = append(lines,
		"Use the shortest path to the expected result. Avoid extra inspection when the next edit, build, publish, file delivery, or final action is already clear.",
		"Keep at least two tool calls for delivery when the requested link or file has not been delivered yet.",
	)
	return strings.Join(lines, "\n")
}

func runtimeMeterLine(state agentTaskState, promptTokensInUse int64, limits reachableLimits, elapsed time.Duration) string {
	parts := []string{}
	if windowTokens := state.Options.ContextWindowTokens; windowTokens > 0 && len(state.Observations) > 0 {
		usedTokens := int(promptTokensInUse)
		if usedTokens == 0 {
			usedTokens = estimateObservedContextTokens(state.Observations)
		}
		percent := min(usedTokens*100/windowTokens, 100)
		parts = append(parts, fmt.Sprintf("context ~%s/%s tokens (%d%%)", formatMeterTokenCount(usedTokens), formatMeterTokenCount(windowTokens), percent))
	}
	if elapsed >= time.Second && limits.MaxWorkDuration > 0 {
		parts = append(parts, fmt.Sprintf("elapsed %ds/%ds", int(elapsed.Seconds()), int(limits.MaxWorkDuration.Seconds())))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Meter: " + strings.Join(parts, " · ") + "."
}

func estimateObservedContextTokens(observations []turnObservation) int {
	totalBytes := 0
	for _, observation := range observations {
		totalBytes += len(observation.ContentText()) + len(observation.ToolInput) + len(observation.AssistantText) + len(observation.ModelReasoning)
	}
	return (totalBytes + charactersPerToken - 1) / charactersPerToken
}

func formatMeterTokenCount(tokens int) string {
	if tokens >= 1000 {
		return fmt.Sprintf("%.1fk", float64(tokens)/1000)
	}
	return fmt.Sprintf("%d", tokens)
}

func requestWithStepWorkingSetTools(request AgentTurnRequest, state agentTaskState) AgentTurnRequest {
	observations := state.Observations
	request.PinnedToolNames = appendUniqueStrings(request.PinnedToolNames, pendingFileDeliveryToolNames(request, observations)...)
	request.PinnedToolNames = appendUniqueStrings(request.PinnedToolNames, observedSuggestedNextToolNames(observations)...)
	request.PinnedToolNames = appendUniqueStrings(request.PinnedToolNames, equippedToolNames(observations)...)
	return request
}

func toolNamesExcept(toolNames []string, excludedToolNames []string) []string {
	remaining := []string{}
	for _, toolName := range toolNames {
		if stringSliceContains(excludedToolNames, toolName) {
			continue
		}
		remaining = append(remaining, toolName)
	}
	return remaining
}

func pendingFileDeliveryToolNames(request AgentTurnRequest, observations []turnObservation) []string {
	if !expectedResultRequiresFileAttachment(request.OutcomeContract) || hasSuccessfulArtifactDeliveryObservation(observations) {
		return nil
	}
	return availableFileDeliveryToolNames(request)
}

func availableFileDeliveryToolNames(request AgentTurnRequest) []string {
	toolNames := []string{toolcontract.BashToolName, toolcontract.FileDeliverToolName}
	if request.ToolSet == nil {
		return toolNames
	}
	return registeredToolNamesOnly(request.ToolSet, toolNames)
}

func hasSuccessfulArtifactDeliveryObservation(observations []turnObservation) bool {
	for _, observation := range observations {
		if !observation.Failed() && toolexposure.IsArtifactDeliveryTool(observation.Tool) {
			return true
		}
	}
	return false
}

func instructionBundleFromTurnRequest(request AgentTurnRequest) InstructionBundle {
	return InstructionBundle{
		Prompt:         request.InstructionPrompt,
		SkillPrompt:    request.SkillPrompt,
		Skills:         append([]SkillInstruction{}, request.AvailableSkills...),
		Sources:        append([]InstructionSource{}, request.InstructionSources...),
		SkillDecisions: append([]SkillSelectionDecision{}, request.SkillDecisions...),
	}
}

func (agentTurnRunner *AgentTurnRunner) buildTurnMessages(request AgentTurnRequest, observations []turnObservation, executionState ExecutionState) []model.Message {
	return (PromptAssembler{}).BuildTurnMessages(
		request,
		observations,
		systemInstructionFor(agentTurnRunner.options, request).Text(),
		buildAgentToolDescription(request.ToolSet),
		executionState,
	)
}
