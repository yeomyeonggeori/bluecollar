package loop

import (
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	quickpactionTargetContextPercent = 30
	quickpactionPreserveRecentCount  = 2
	quickpactionStubPrefix           = "[quickpaction removed this "
)

func quickpactionTargetTokens(contextWindowTokens int, currentTokens int) int {
	halfCurrent := currentTokens / 2
	if halfCurrent <= 0 {
		return currentTokens
	}
	if contextWindowTokens <= 0 {
		thirtyPercentDefault := defaultCompactionTriggerTokens / 2
		return min(thirtyPercentDefault, halfCurrent)
	}
	thirtyPercentWindow := contextWindowTokens * quickpactionTargetContextPercent / 100
	if thirtyPercentWindow <= 0 {
		return halfCurrent
	}
	return min(thirtyPercentWindow, halfCurrent)
}

func quickpactionStubText(content string, isError bool, toolName string) string {
	kind := "result"
	if isError {
		kind = "error result"
	}
	rerunHint := "re-run the tool if needed"
	if trimmedTool := strings.TrimSpace(toolName); trimmedTool != "" {
		rerunHint = "re-run " + trimmedTool + " if needed"
	}
	return fmt.Sprintf("%s%s (%d chars); %s]", quickpactionStubPrefix, kind, len(content), rerunHint)
}

func quickpactionShorterStub(content string, isError bool, toolName string) (string, bool) {
	if strings.HasPrefix(content, quickpactionStubPrefix) {
		return "", false
	}
	stub := quickpactionStubText(content, isError, toolName)
	if len(stub) >= len(content) {
		return "", false
	}
	return stub, true
}

func quickpactOldestToolResults(observations []turnObservation, pinnedObservationIDs map[string]bool, estimatedTokens int, targetTokens int) ([]turnObservation, int, int) {
	cutoff := len(observations) - quickpactionPreserveRecentCount
	if cutoff <= 0 || estimatedTokens <= targetTokens {
		return observations, estimatedTokens, 0
	}
	compacted := make([]turnObservation, len(observations))
	copy(compacted, observations)
	currentTokens := estimatedTokens
	stubbedCount := 0
	for index := 0; index < cutoff && currentTokens > targetTokens; index++ {
		observation := compacted[index]
		if strings.TrimSpace(observation.Tool) == "" || pinnedObservationIDs[strings.TrimSpace(observation.ObservationID)] {
			continue
		}
		content := observation.ContentText()
		stub, isShorter := quickpactionShorterStub(content, observation.Failed(), observation.Tool)
		if !isShorter {
			continue
		}
		savedBytes := len(content) - len(stub)
		compacted[index].Output.Content = stub
		compacted[index].Output.Data = nil
		currentTokens -= savedBytes / charactersPerToken
		stubbedCount++
	}
	if stubbedCount == 0 {
		return observations, estimatedTokens, 0
	}
	return compacted, currentTokens, stubbedCount
}

func quickpactStripOldestToolCalls(observations []turnObservation, pinnedObservationIDs map[string]bool, estimatedTokens int, targetTokens int) ([]turnObservation, int, int) {
	cutoff := len(observations) - quickpactionPreserveRecentCount
	if cutoff <= 0 || estimatedTokens <= targetTokens {
		return observations, estimatedTokens, 0
	}
	candidateIDs := []string{}
	currentTokens := estimatedTokens
	for index := 0; index < cutoff && currentTokens > targetTokens; index++ {
		observation := observations[index]
		observationID := strings.TrimSpace(observation.ObservationID)
		if strings.TrimSpace(observation.Tool) == "" || pinnedObservationIDs[observationID] {
			continue
		}
		savedBytes := len(observation.ContentText()) + len(observation.ToolInput) + len(observation.Tool)
		if savedBytes <= 0 {
			continue
		}
		candidateIDs = append(candidateIDs, observationID)
		currentTokens -= savedBytes / charactersPerToken
	}
	safeOmissions := stringSet(omissionsKeepingDependencies(candidateIDs, observations))
	if len(safeOmissions) == 0 {
		return observations, estimatedTokens, 0
	}
	compacted := make([]turnObservation, 0, len(observations))
	strippedCount := 0
	for _, observation := range observations {
		observationID := strings.TrimSpace(observation.ObservationID)
		if !safeOmissions[observationID] {
			compacted = append(compacted, observation)
			continue
		}
		strippedCount++
		if strings.TrimSpace(observation.AssistantText) != "" {
			compacted = append(compacted, assistantOnlyObservation(observation))
		}
	}
	return compacted, currentTokens, strippedCount
}

func (agentTurnRunner *AgentTurnRunner) quickpactPromptObservations(taskRunID string, state agentTaskState, promptObservations []turnObservation, pinnedObservationIDs map[string]bool, estimatedTokens int) ([]turnObservation, int) {
	triggerTokens := compactionTriggerTokenThreshold(state.Options.ContextWindowTokens)
	targetTokens := quickpactionTargetTokens(state.Options.ContextWindowTokens, estimatedTokens)

	stubbed, estimatedAfterStub, stubbedCount := quickpactOldestToolResults(promptObservations, pinnedObservationIDs, estimatedTokens, targetTokens)
	working := stubbed
	afterTokens := estimatedTokens
	if stubbedCount > 0 {
		afterTokens = agentTurnRunner.estimateActionPromptTokenCount(withPromptObservations(state, working))
		if afterTokens >= estimatedTokens {
			working = promptObservations
			afterTokens = estimatedTokens
			stubbedCount = 0
		}
	}

	strippedCount := 0
	if afterTokens > triggerTokens {
		candidateBase := working
		if estimatedAfterStub < afterTokens {
			estimatedAfterStub = afterTokens
		}
		stripped, _, count := quickpactStripOldestToolCalls(candidateBase, pinnedObservationIDs, estimatedAfterStub, targetTokens)
		if count > 0 {
			strippedTokens := agentTurnRunner.estimateActionPromptTokenCount(withPromptObservations(state, stripped))
			if strippedTokens < afterTokens {
				working = stripped
				afterTokens = strippedTokens
				strippedCount = count
			}
		}
	}

	if stubbedCount == 0 && strippedCount == 0 {
		return promptObservations, estimatedTokens
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentToolResultsPruned, marshalEventBody(map[string]any{
		"strategy":              "quickpaction",
		"estimatedTokensBefore": estimatedTokens,
		"estimatedTokensAfter":  afterTokens,
		"targetTokens":          targetTokens,
		"stubbedCount":          stubbedCount,
		"strippedCount":         strippedCount,
	}))
	return working, afterTokens
}
