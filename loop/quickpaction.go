package loop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	quickpactionTargetContextPercent = 30
	quickpactionPreserveRecentCount  = 2
	quickpactionStubPrefix           = "[quickpaction removed this "
)

// What was removed stays removed: choosing again from the whole history on every step
// moves the cut each time, which rewrites the prompt's prefix and misses the cache.
type toolResultPruning struct {
	StubbedObservationIDs  []string `json:"stubbedObservationIDs"`
	StrippedObservationIDs []string `json:"strippedObservationIDs"`
}

type toolResultsPrunedEvent struct {
	toolResultPruning
	Strategy              string `json:"strategy"`
	EstimatedTokensBefore int    `json:"estimatedTokensBefore"`
	EstimatedTokensAfter  int    `json:"estimatedTokensAfter"`
	TargetTokens          int    `json:"targetTokens"`
	StubbedCount          int    `json:"stubbedCount"`
	StrippedCount         int    `json:"strippedCount"`
}

func latestToolResultPruning(events []agentcontract.TaskEvent) toolResultPruning {
	for index := len(events) - 1; index >= 0; index-- {
		if strings.TrimSpace(events[index].Name) != agentcontract.TaskEventAgentToolResultsPruned {
			continue
		}
		var pruning toolResultPruning
		if json.Unmarshal([]byte(events[index].Body), &pruning) == nil {
			return pruning
		}
	}
	return toolResultPruning{}
}

func (pruning toolResultPruning) appliedTo(observations []turnObservation, pinnedObservationIDs map[string]bool) []turnObservation {
	stubbedIDs := stringSet(pruning.StubbedObservationIDs)
	strippedIDs := stringSet(pruning.StrippedObservationIDs)
	applied := make([]turnObservation, 0, len(observations))
	for _, observation := range observations {
		observationID := strings.TrimSpace(observation.ObservationID)
		if pinnedObservationIDs[observationID] {
			applied = append(applied, observation)
			continue
		}
		if strippedIDs[observationID] {
			if strings.TrimSpace(observation.AssistantText) != "" {
				applied = append(applied, assistantOnlyObservation(observation))
			}
			continue
		}
		if stubbedIDs[observationID] {
			observation, _ = quickpactedObservation(observation)
		}
		applied = append(applied, observation)
	}
	return applied
}

func quickpactedObservation(observation turnObservation) (turnObservation, bool) {
	stub, isShorter := quickpactionShorterStub(observation.ContentText(), observation.Failed(), observation.Tool)
	if !isShorter {
		return observation, false
	}
	observation.Output.Content = stub
	observation.Output.Data = nil
	return observation, true
}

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
	return fmt.Sprintf("%s%s (%d chars) to free context; the call ran, and what you concluded from it is in your later messages. Call %s again only if what it reads has changed since or you need an exact value]", quickpactionStubPrefix, kind, len(content), firstNonEmptyString(strings.TrimSpace(toolName), "the tool"))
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

func quickpactOldestToolResults(observations []turnObservation, pinnedObservationIDs map[string]bool, estimatedTokens int, targetTokens int) ([]turnObservation, int, []string) {
	cutoff := len(observations) - quickpactionPreserveRecentCount
	if cutoff <= 0 || estimatedTokens <= targetTokens {
		return observations, estimatedTokens, nil
	}
	compacted := append([]turnObservation{}, observations...)
	currentTokens := estimatedTokens
	stubbedIDs := []string{}
	for index := 0; index < cutoff && currentTokens > targetTokens; index++ {
		observation := compacted[index]
		observationID := strings.TrimSpace(observation.ObservationID)
		if strings.TrimSpace(observation.Tool) == "" || pinnedObservationIDs[observationID] {
			continue
		}
		stubbed, isShorter := quickpactedObservation(observation)
		if !isShorter {
			continue
		}
		compacted[index] = stubbed
		currentTokens -= (len(observation.ContentText()) - len(stubbed.ContentText())) / charactersPerToken
		stubbedIDs = append(stubbedIDs, observationID)
	}
	return compacted, currentTokens, stubbedIDs
}

func toolCallsToStrip(observations []turnObservation, pinnedObservationIDs map[string]bool, estimatedTokens int, targetTokens int) []string {
	cutoff := len(observations) - quickpactionPreserveRecentCount
	candidateIDs := []string{}
	currentTokens := estimatedTokens
	for index := 0; index < cutoff && currentTokens > targetTokens; index++ {
		observation := observations[index]
		observationID := strings.TrimSpace(observation.ObservationID)
		if strings.TrimSpace(observation.Tool) == "" || pinnedObservationIDs[observationID] {
			continue
		}
		savedBytes := len(observation.ContentText()) + len(observation.ToolInput) + len(observation.Tool)
		candidateIDs = append(candidateIDs, observationID)
		currentTokens -= savedBytes / charactersPerToken
	}
	return omissionsKeepingDependencies(candidateIDs, observations)
}

func (agentTurnRunner *AgentTurnRunner) quickpactPrompt(state agentTaskState, previous toolResultPruning, pinnedObservationIDs map[string]bool, estimatedTokens int) (agentTaskState, toolResultsPrunedEvent) {
	targetTokens := quickpactionTargetTokens(state.Options.ContextWindowTokens, estimatedTokens)
	observations, _, stubbedIDs := quickpactOldestToolResults(state.Observations, pinnedObservationIDs, estimatedTokens, targetTokens)
	quickpacted := withPromptObservations(state, observations)
	afterTokens := agentTurnRunner.estimateActionPromptTokenCount(quickpacted)

	strippedIDs := []string{}
	if afterTokens > compactionTriggerTokenThreshold(state.Options.ContextWindowTokens) {
		strippedIDs = toolCallsToStrip(observations, pinnedObservationIDs, afterTokens, targetTokens)
		quickpacted = withPromptObservations(state, toolResultPruning{StrippedObservationIDs: strippedIDs}.appliedTo(observations, pinnedObservationIDs))
		afterTokens = agentTurnRunner.estimateActionPromptTokenCount(quickpacted)
	}

	return quickpacted, toolResultsPrunedEvent{
		toolResultPruning: toolResultPruning{
			StubbedObservationIDs:  appendMissingStrings(previous.StubbedObservationIDs, stubbedIDs),
			StrippedObservationIDs: appendMissingStrings(previous.StrippedObservationIDs, strippedIDs),
		},
		Strategy:              "quickpaction",
		EstimatedTokensBefore: estimatedTokens,
		EstimatedTokensAfter:  afterTokens,
		TargetTokens:          targetTokens,
		StubbedCount:          len(stubbedIDs),
		StrippedCount:         len(strippedIDs),
	}
}

func (agentTurnRunner *AgentTurnRunner) keepQuickpacted(taskRunID string, quickpacted agentTaskState, pruned toolResultsPrunedEvent) agentTaskState {
	if pruned.StubbedCount+pruned.StrippedCount > 0 {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentToolResultsPruned, marshalEventBody(pruned))
	}
	return quickpacted
}
