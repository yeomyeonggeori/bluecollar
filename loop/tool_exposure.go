package loop

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func toolSetForAgentTurn(toolSet *toolcontract.ToolSet, instructionBundle InstructionBundle, request AgentRequest, outcomeContract OutcomeContract, startingToolNames []string, observations []turnObservation) (*toolcontract.ToolSet, ToolExposureEvent) {
	if toolSet == nil {
		return nil, ToolExposureEvent{}
	}
	alwaysDescribed := exposableToolNames(toolSet,
		toolSet.BuiltInToolNames(),
		activeRecoveryToolNames(observations),
		fileDeliveryToolNamesFor(outcomeContract),
		startingToolNames,
		calledToolNames(observations),
	)
	pinnedToolNames := exposableToolNames(toolSet, request.PinnedToolNames)
	skillToolNames := exposableToolNames(toolSet, selectedSkillToolNames(instructionBundle))
	chosenToolNames := toolNamesExcept(appendUniqueStrings(pinnedToolNames, skillToolNames...), alwaysDescribed)
	fittingToolNames, undescribedToolNames := toolNamesDescribedWithin(toolResultContextLimit, toolSet, chosenToolNames)
	describedToolNames := append(alwaysDescribed, fittingToolNames...)
	return toolSet.WithAllowedToolNames(exposedToolIDsForFiltering(describedToolNames)), ToolExposureEvent{
		ExposedToolIDs:       describedToolNames,
		SelectedSkillToolIDs: toolNamesExcept(skillToolNames, undescribedToolNames),
		PinnedGroupToolIDs:   toolNamesExcept(pinnedToolNames, undescribedToolNames),
		UndescribedToolIDs:   undescribedToolNames,
	}
}

func calledToolNames(observations []turnObservation) []string {
	toolNames := []string{}
	for _, observation := range observations {
		if observation.Tool != "" {
			toolNames = appendUniqueStrings(toolNames, observation.Tool)
		}
	}
	return toolNames
}

func toolNamesDescribedWithin(byteLimit int, toolSet *toolcontract.ToolSet, toolNames []string) (fitting []string, undescribed []string) {
	byteCount := 0
	for _, toolName := range toolNames {
		definition, _ := toolSet.ToolDefinition(toolName)
		byteCount += len(definition.ModelFacingDescription()) + len(definition.InputSchema)
		if byteCount > byteLimit {
			undescribed = append(undescribed, toolName)
			continue
		}
		fitting = append(fitting, toolName)
	}
	return fitting, undescribed
}

func exposableToolNames(toolSet *toolcontract.ToolSet, toolNameLists ...[]string) []string {
	exposable := []string{}
	for _, toolNames := range toolNameLists {
		for _, toolName := range toolNames {
			if toolSet.CanExpose(toolName) {
				exposable = appendUniqueStrings(exposable, strings.TrimSpace(toolName))
			}
		}
	}
	return exposable
}

func fileDeliveryToolNamesFor(outcomeContract OutcomeContract) []string {
	if !expectedResultRequiresFileAttachment(outcomeContract) {
		return nil
	}
	return []string{toolcontract.FileDeliverToolName}
}

func selectedSkillToolNames(instructionBundle InstructionBundle) []string {
	skillToolNameLists := [][]string{}
	for _, skillInstruction := range selectedSkillInstructionList(instructionBundle) {
		skillToolNameLists = append(skillToolNameLists, SkillToolNames(skillInstruction))
	}
	return interleaveToolNameLists(skillToolNameLists)
}

func interleaveToolNameLists(toolNameLists [][]string) []string {
	toolNames := []string{}
	for depth := 0; ; depth++ {
		hasRemainingToolName := false
		for _, toolNameList := range toolNameLists {
			if depth >= len(toolNameList) {
				continue
			}
			hasRemainingToolName = true
			toolNames = appendUniqueStrings(toolNames, toolNameList[depth])
		}
		if !hasRemainingToolName {
			return toolNames
		}
	}
}

func exposedToolIDsForFiltering(exposedToolIDs []string) []string {
	if len(exposedToolIDs) > 0 {
		return exposedToolIDs
	}
	return []string{"__bluecollar_no_callable_tools__"}
}

func activeRecoveryToolNames(observations []turnObservation) []string {
	failureDebt, hasFailureDebt := activeFailureDebt(observations)
	if !hasFailureDebt {
		return nil
	}
	toolNames := []string{}
	if failureDebt.LatestFailure.Failure != nil {
		for _, recoveryHint := range failureDebt.LatestFailure.Failure.RecoveryHints {
			toolNames = appendUniqueStrings(toolNames, recoveryHint.ToolNames...)
		}
	}
	if failureDebt.LatestFailure.RecoveryPacket != nil {
		toolNames = appendUniqueStrings(toolNames, failureDebt.LatestFailure.RecoveryPacket.AllowedTools...)
	}
	return filterExhaustedRecoveryToolNames(toolNames, observations)
}

func filterExhaustedRecoveryToolNames(toolNames []string, observations []turnObservation) []string {
	exhaustedToolNames := exhaustedRecoveryToolNames(observations)
	if len(exhaustedToolNames) == 0 {
		return appendUniqueStrings(toolNames)
	}
	filteredToolNames := []string{}
	for _, toolName := range toolNames {
		trimmedToolName := strings.TrimSpace(toolName)
		if trimmedToolName == "" || exhaustedToolNames[trimmedToolName] {
			continue
		}
		filteredToolNames = appendUniqueStrings(filteredToolNames, trimmedToolName)
	}
	return filteredToolNames
}

func exhaustedRecoveryToolNames(observations []turnObservation) map[string]bool {
	exhaustedToolNames := map[string]bool{}
	for _, observation := range observations {
		if observationLooksLikeFileReadRepeat(observation) {
			exhaustedToolNames["file_read"] = true
			continue
		}
		if !observationLooksLikeRecoveryBudgetExhausted(observation) {
			continue
		}
		toolName := strings.TrimSpace(observation.Tool)
		if toolName != "" {
			exhaustedToolNames[toolName] = true
		}
	}
	return exhaustedToolNames
}

func observationLooksLikeFileReadRepeat(observation turnObservation) bool {
	return strings.TrimSpace(observation.Tool) == "file_read" &&
		observation.Failure != nil &&
		strings.TrimSpace(observation.Failure.Stage) == "file_read_repeat"
}

func observationLooksLikeRecoveryBudgetExhausted(observation turnObservation) bool {
	return strings.TrimSpace(observation.Action) == "policy" &&
		strings.TrimSpace(observation.RecoveryStep) != "" &&
		strings.TrimSpace(observation.PolicyCode) == "recovery_budget_exhausted"
}
