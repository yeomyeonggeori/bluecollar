package loop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	quickpactionTargetContextPercent = 30
	quickpactionRoomContextPercent   = 20
	quickpactionLimitContextPercent  = 80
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

func latestToolResultsPruned(events []agentcontract.TaskEvent) toolResultsPrunedEvent {
	for index := len(events) - 1; index >= 0; index-- {
		if strings.TrimSpace(events[index].Name) != agentcontract.TaskEventAgentToolResultsPruned {
			continue
		}
		var pruned toolResultsPrunedEvent
		if json.Unmarshal([]byte(events[index].Body), &pruned) == nil {
			return pruned
		}
	}
	return toolResultsPrunedEvent{}
}

// When most of the prompt cannot be trimmed, a cut frees little and the next step would ask
// for another one. Waiting until the prompt has grown again lets the steps between reuse it.
func nextQuickpactionTokens(previous toolResultsPrunedEvent, contextWindowTokens int) int {
	trigger := compactionTriggerTokenThreshold(contextWindowTokens)
	windowTokens := trigger * 100 / conversationShareOfContextPercent
	grownTokens := previous.EstimatedTokensAfter + windowTokens*quickpactionRoomContextPercent/100
	return max(trigger, min(grownTokens, windowTokens*quickpactionLimitContextPercent/100))
}

func (pruning toolResultPruning) appliedTo(state agentTaskState) agentTaskState {
	stubbedIDs := stringSet(pruning.StubbedObservationIDs)
	strippedIDs := stringSet(pruning.StrippedObservationIDs)
	applied := make([]turnObservation, 0, len(state.Observations))
	for _, observation := range state.Observations {
		observationID := strings.TrimSpace(observation.ObservationID)
		if strippedIDs[observationID] {
			if strings.TrimSpace(observation.AssistantText) != "" || len(observation.Effects) > 0 {
				applied = append(applied, assistantOnlyObservation(observation))
			}
			continue
		}
		if stubbedIDs[observationID] {
			observation, _ = quickpactedObservation(observation)
		}
		applied = append(applied, observation)
	}
	return withPromptObservations(state, applied)
}

func isTrimmableCall(observation turnObservation) bool {
	return isToolCallObservation(observation) && strings.TrimSpace(observation.Tool) != ""
}

func quickpactedObservation(observation turnObservation) (turnObservation, bool) {
	content := observation.ContentText()
	stub := quickpactionStubText(observation)
	if strings.HasPrefix(content, quickpactionStubPrefix) || len(stub) >= len(content) {
		return observation, false
	}
	observation.Output.Content = stub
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

func quickpactionStubText(observation turnObservation) string {
	kind := "result"
	if observation.Failed() {
		kind = "error result"
	}
	advice := "Call " + firstNonEmptyString(strings.TrimSpace(observation.Tool), "the tool") + " again only if what it reads has changed since or you need an exact value"
	if observation.SavedOutput != "" {
		advice = "The whole output is saved at " + observation.SavedOutput
	}
	return fmt.Sprintf("%s%s (%d chars) to free context; the call ran, and what you concluded from it is in your later messages. %s]", quickpactionStubPrefix, kind, len(observation.ContentText()), advice)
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
		if !isTrimmableCall(observation) || pinnedObservationIDs[observationID] {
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

func toolCallsToStrip(observations []turnObservation, estimatedTokens int, targetTokens int) []string {
	unstrippableIDs := unstrippableObservationIDs(observations)
	candidateIDs := []string{}
	for _, observation := range observations[:max(len(observations)-quickpactionPreserveRecentCount, 0)] {
		if isTrimmableCall(observation) && !unstrippableIDs[observation.ObservationID] {
			candidateIDs = append(candidateIDs, observation.ObservationID)
		}
	}
	freeableIDs := stringSet(omissionsKeepingDependencies(candidateIDs, observations))
	strippedIDs := []string{}
	for _, observation := range observations {
		if estimatedTokens <= targetTokens {
			break
		}
		if freeableIDs[observation.ObservationID] {
			strippedIDs = append(strippedIDs, observation.ObservationID)
			estimatedTokens -= strippableTokens(observation)
		}
	}
	return omissionsKeepingDependencies(strippedIDs, observations)
}

func strippableTokens(observation turnObservation) int {
	textBytes := len(observation.ContentText()) + len(observation.ToolInput) + len(observation.Tool) + len(observation.ModelReasoning)
	imageMessage := toolResultImageContextMessage([]turnObservation{observation})
	return textBytes/charactersPerToken + estimatePromptTokenCount([]model.Message{imageMessage})
}

func (agentTurnRunner *AgentTurnRunner) quickpactPrompt(state agentTaskState, previous toolResultsPrunedEvent, pinnedObservationIDs map[string]bool, estimatedTokens int) (agentTaskState, toolResultsPrunedEvent) {
	targetTokens := quickpactionTargetTokens(state.Options.ContextWindowTokens, estimatedTokens)
	observations, _, stubbedIDs := quickpactOldestToolResults(state.Observations, pinnedObservationIDs, estimatedTokens, targetTokens)
	quickpacted := withPromptObservations(state, observations)
	afterTokens := agentTurnRunner.estimateActionPromptTokenCount(quickpacted)

	strippedIDs := []string{}
	if afterTokens > compactionTriggerTokenThreshold(state.Options.ContextWindowTokens) {
		strippedIDs = toolCallsToStrip(observations, afterTokens, targetTokens)
		quickpacted = toolResultPruning{StrippedObservationIDs: strippedIDs}.appliedTo(quickpacted)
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
