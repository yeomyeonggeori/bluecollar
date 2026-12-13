package loop

import (
	"encoding/json"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func withCallsLeftBehind(observations []turnObservation, events []agentcontract.TaskEvent) []turnObservation {
	leftBehind := callsLeftBehind(events)
	if len(leftBehind) == 0 {
		return observations
	}
	return append(observations, notRunObservation(nextObservationIDForObservations(observations), leftBehind, batchStoppedByTurnEnd, maxSummaryTextLength))
}

func callsLeftBehind(events []agentcontract.TaskEvent) []turnActionDocument {
	var leftBehind []turnActionDocument
	for _, event := range events {
		switch event.Name {
		case agentcontract.TaskEventAgentContextSummary:
			leftBehind = nil
		case agentcontract.TaskEventAgentAction:
			var action turnActionDocument
			if json.Unmarshal([]byte(event.Body), &action) != nil {
				return nil
			}
			leftBehind = callsLeftAfter(leftBehind, action)
		}
	}
	return leftBehind
}

func callsLeftAfter(leftBehind []turnActionDocument, action turnActionDocument) []turnActionDocument {
	if len(action.BatchedActions) > 0 {
		batch, _ := withoutRepeatedCalls(action)
		return batch
	}
	if len(leftBehind) > 0 && isSameAction(leftBehind[0], action) {
		return leftBehind[1:]
	}
	return nil
}

func isSameAction(left turnActionDocument, right turnActionDocument) bool {
	return left.Action == right.Action && left.Message == right.Message &&
		canonicalToolCallKey(left.ToolName, left.ToolInput) == canonicalToolCallKey(right.ToolName, right.ToolInput)
}
