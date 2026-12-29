package loop

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const (
	quickpactionTargetContextPercent = 30
	quickpactionRoomContextPercent   = 20
	quickpactionLimitContextPercent  = 80
	quickpactionPreserveRecentCount  = 2
	quickpactionErrorKeptCharacters  = 1000
	quickpactionLabelCharacters      = 120
	quickpactionNotePrefix           = "[quickpaction removed "
)

// What was removed stays removed: choosing again from the whole history on every step
// moves the cut each time, which rewrites the prompt's prefix and misses the cache. The notes
// are kept as written, because the names they carry depend on what was visible at the cut.
type toolResultPruning struct {
	ResultNotes map[string]string `json:"resultNotes"`
	CallNotes   map[string]string `json:"callNotes"`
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
	applied := make([]turnObservation, 0, len(state.Observations))
	for _, observation := range state.Observations {
		observationID := strings.TrimSpace(observation.ObservationID)
		if note, isRemoved := pruning.CallNotes[observationID]; isRemoved {
			applied = append(applied, observationWithCallNote(observation, note))
			continue
		}
		if note, isShortened := pruning.ResultNotes[observationID]; isShortened {
			observation.Output.Content = note
		}
		applied = append(applied, observation)
	}
	return withPromptObservations(state, applied)
}

func (pruning toolResultPruning) mergedWith(added toolResultPruning) toolResultPruning {
	merged := toolResultPruning{ResultNotes: map[string]string{}, CallNotes: map[string]string{}}
	maps.Copy(merged.ResultNotes, pruning.ResultNotes)
	maps.Copy(merged.ResultNotes, added.ResultNotes)
	maps.Copy(merged.CallNotes, pruning.CallNotes)
	maps.Copy(merged.CallNotes, added.CallNotes)
	return merged
}

func observationWithCallNote(observation turnObservation, note string) turnObservation {
	words := assistantOnlyObservation(observation)
	words.Output.Content = strings.TrimSpace(observation.AssistantText + "\n" + note)
	return words
}

func isTrimmableCall(observation turnObservation) bool {
	return isToolCallObservation(observation) && strings.TrimSpace(observation.Tool) != ""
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

func resultNote(observation turnObservation, names []string) string {
	content := observation.ContentText()
	if observation.Failed() {
		return fmt.Sprintf("%s\n%sthe rest of this error (%d chars) to free context.%s]", textPrefix(content, quickpactionErrorKeptCharacters), quickpactionNotePrefix, len(content), namesSentence(names))
	}
	advice := "Call it again only if its source has changed since or you need an exact value."
	if observation.SavedOutput != "" {
		advice = "The full output is saved to: " + observation.SavedOutput
	}
	return fmt.Sprintf("%sthis result (%d chars) to free context. The call ran, and your later messages say what you concluded.%s %s]", quickpactionNotePrefix, len(content), namesSentence(names), advice)
}

func callNote(observation turnObservation, label string, names []string) string {
	outcome := "finished call"
	if observation.Failed() {
		outcome = "failed call"
	}
	return fmt.Sprintf("%sa %s to free context: %s.%s]", quickpactionNotePrefix, outcome, label, namesSentence(names))
}

func callLabel(observation turnObservation) string {
	return strings.TrimSpace(observation.Tool + " " + textPrefix(compactWhitespace(string(observation.ToolInput)), quickpactionLabelCharacters))
}

func namesSentence(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return " Names in it: " + strings.Join(names, ", ") + "."
}

func textPrefix(text string, maximumBytes int) string {
	if len(text) <= maximumBytes {
		return text
	}
	return strings.ToValidUTF8(text[:maximumBytes], "")
}

// The newest results, and the newest work that fits in half of the target, are never touched.
func recentObservationStart(observations []turnObservation, targetTokens int) int {
	usedTokens := 0
	for index := len(observations) - 1; index >= 0; index-- {
		usedTokens += observationTokens(observations[index])
		if len(observations)-index > quickpactionPreserveRecentCount && usedTokens > targetTokens/2 {
			return index + 1
		}
	}
	return 0
}

func shortenOldestResults(observations []turnObservation, names nameLedger, pinnedObservationIDs map[string]bool, estimatedTokens int, targetTokens int) map[string]string {
	notes := map[string]string{}
	for _, observation := range observations[:recentObservationStart(observations, targetTokens)] {
		if estimatedTokens <= targetTokens {
			break
		}
		content := observation.ContentText()
		observationID := strings.TrimSpace(observation.ObservationID)
		if !isTrimmableCall(observation) || pinnedObservationIDs[observationID] || strings.Contains(content, quickpactionNotePrefix) || len(resultNote(observation, nil)) >= len(content) {
			continue
		}
		stillShown := observation.SavedOutput
		if observation.Failed() {
			stillShown = textPrefix(content, quickpactionErrorKeptCharacters)
		}
		note := resultNote(observation, names.remove(content, stillShown))
		if len(note) >= len(content) {
			continue
		}
		notes[observationID] = note
		estimatedTokens -= (len(content) - len(note)) / charactersPerToken
	}
	return notes
}

func removeOldestCalls(observations []turnObservation, names nameLedger, estimatedTokens int, targetTokens int) map[string]string {
	unremovableIDs := unstrippableObservationIDs(observations)
	candidateIDs := []string{}
	for _, observation := range observations[:recentObservationStart(observations, targetTokens)] {
		if isTrimmableCall(observation) && !unremovableIDs[observation.ObservationID] {
			candidateIDs = append(candidateIDs, observation.ObservationID)
		}
	}
	removableIDs := stringSet(omissionsKeepingDependencies(candidateIDs, observations))
	removedIDs := []string{}
	for _, observation := range observations {
		if estimatedTokens <= targetTokens {
			break
		}
		if !removableIDs[observation.ObservationID] {
			continue
		}
		removedIDs = append(removedIDs, observation.ObservationID)
		estimatedTokens -= observationTokens(observation) - (quickpactionNamesMaximumCharacters+quickpactionLabelCharacters)/charactersPerToken
	}
	keptWithDependencies := stringSet(omissionsKeepingDependencies(removedIDs, observations))
	notes := map[string]string{}
	for _, observation := range observations {
		if !keptWithDependencies[observation.ObservationID] {
			continue
		}
		label := callLabel(observation)
		notes[observation.ObservationID] = callNote(observation, label, names.remove(string(observation.ToolInput)+"\n"+observation.ContentText(), label))
	}
	return notes
}

func observationTokens(observation turnObservation) int {
	textBytes := len(observation.ContentText()) + len(observation.ToolInput) + len(observation.Tool) + len(observation.ModelReasoning)
	imageMessage := toolResultImageContextMessage([]turnObservation{observation})
	return textBytes/charactersPerToken + estimatePromptTokenCount([]model.Message{imageMessage})
}

func (agentTurnRunner *AgentTurnRunner) quickpactPrompt(state agentTaskState, previous toolResultsPrunedEvent, pinnedObservationIDs map[string]bool, estimatedTokens int) (agentTaskState, toolResultsPrunedEvent) {
	targetTokens := quickpactionTargetTokens(state.Options.ContextWindowTokens, estimatedTokens)
	names := newNameLedger(state.Observations)
	added := toolResultPruning{ResultNotes: shortenOldestResults(state.Observations, names, pinnedObservationIDs, estimatedTokens, targetTokens)}
	quickpacted := added.appliedTo(state)
	afterTokens := agentTurnRunner.estimateActionPromptTokenCount(quickpacted)

	if afterTokens > compactionTriggerTokenThreshold(state.Options.ContextWindowTokens) {
		added.CallNotes = removeOldestCalls(quickpacted.Observations, names, afterTokens, targetTokens)
		quickpacted = toolResultPruning{CallNotes: added.CallNotes}.appliedTo(quickpacted)
		afterTokens = agentTurnRunner.estimateActionPromptTokenCount(quickpacted)
	}

	return quickpacted, toolResultsPrunedEvent{
		toolResultPruning:     previous.mergedWith(added),
		Strategy:              "quickpaction",
		EstimatedTokensBefore: estimatedTokens,
		EstimatedTokensAfter:  afterTokens,
		TargetTokens:          targetTokens,
		StubbedCount:          len(added.ResultNotes),
		StrippedCount:         len(added.CallNotes),
	}
}

func (agentTurnRunner *AgentTurnRunner) keepQuickpacted(taskRunID string, quickpacted agentTaskState, pruned toolResultsPrunedEvent) agentTaskState {
	if pruned.StubbedCount+pruned.StrippedCount > 0 {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentToolResultsPruned, marshalEventBody(pruned))
	}
	return quickpacted
}
