package loop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const (
	batchStoppedByFailure       = "an earlier call from the same response failed"
	batchStoppedByRuntimeNote   = "the runtime added a note to an earlier call from the same response"
	batchStoppedByRepeat        = "an earlier call from the same response returned exactly what an earlier call had"
	batchStoppedByLimitPressure = "the run's budget is running low"
	batchSkippedRepeat          = "each repeats a call made earlier in the same response"
	batchStoppedByTurnEnd       = "the task stopped at an earlier call from the same response"
)

type callsNotRunRecord struct {
	Reason      string          `json:"reason"`
	CallCount   int             `json:"callCount"`
	Observation turnObservation `json:"observation"`
}

type droppedCall struct {
	text  string
	count int
}

func batchStopReason(observations []turnObservation) (string, bool) {
	if len(observations) == 0 {
		return "", false
	}
	last := observations[len(observations)-1]
	switch {
	case last.Action == "policy":
		return batchStoppedByRuntimeNote, true
	case last.Failed():
		return batchStoppedByFailure, true
	case last.RepeatsObservationID != "":
		return batchStoppedByRepeat, true
	}
	return "", false
}

func (agentTurnRunner *AgentTurnRunner) dropPendingBatchedActions(taskRunID string, state *agentTaskState, reason string) {
	agentTurnRunner.recordCallsNotRun(taskRunID, state, state.PendingBatchedActions, reason)
	clearPendingBatchedActions(state)
}

func (agentTurnRunner *AgentTurnRunner) recordCallsNotRun(taskRunID string, state *agentTaskState, calls []turnActionDocument, reason string) {
	if len(calls) == 0 {
		return
	}
	observation := notRunObservation(nextObservationIDForObservations(state.Observations), calls, reason, agentTurnRunner.toolResultLimit())
	state.Observations = append(state.Observations, observation)
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentCallsNotRun, marshalEventBody(callsNotRunRecord{Reason: reason, CallCount: len(calls), Observation: observation}))
}

func unrunChainCalls(state agentTaskState, actionDocument turnActionDocument) []turnActionDocument {
	return append(append([]turnActionDocument{}, state.PendingBatchedActions...), actionDocument.BatchedActions...)
}

func notRunObservationFromTaskEvent(event agentcontract.TaskEvent) (turnObservation, bool) {
	if event.Name != agentcontract.TaskEventAgentCallsNotRun {
		return turnObservation{}, false
	}
	var record callsNotRunRecord
	if json.Unmarshal([]byte(event.Body), &record) != nil || strings.TrimSpace(record.Observation.ObservationID) == "" {
		return turnObservation{}, false
	}
	return record.Observation, true
}

func notRunObservation(observationID string, dropped []turnActionDocument, reason string, characterLimit int) turnObservation {
	return newContentObservation(observationID, "not_run", "", notRunMessage(dropped, reason, characterLimit))
}

func notRunMessage(dropped []turnActionDocument, reason string, characterLimit int) string {
	message := fmt.Sprintf("Not run: %s, so %d calls from that response were not made and changed nothing. Make again any that are still needed:", reason, len(dropped))
	calls := distinctDroppedCalls(dropped)
	for index, call := range calls {
		line := "\n- " + call.text + repetitionSuffix(call.count)
		if len(message)+len(line) > characterLimit {
			return message + fmt.Sprintf("\n- and %d more distinct calls", len(calls)-index)
		}
		message += line
	}
	return message
}

func withoutRepeatedCalls(actionDocument turnActionDocument) ([]turnActionDocument, []turnActionDocument) {
	seenKeys := map[string]bool{canonicalToolCallKey(actionDocument.ToolName, actionDocument.ToolInput): true}
	batch := []turnActionDocument{}
	repeats := []turnActionDocument{}
	for _, action := range actionDocument.BatchedActions {
		if action.Action != "continue" {
			batch = append(batch, action)
			continue
		}
		key := canonicalToolCallKey(action.ToolName, action.ToolInput)
		if seenKeys[key] {
			repeats = append(repeats, action)
			continue
		}
		seenKeys[key] = true
		batch = append(batch, action)
	}
	return batch, repeats
}

func distinctDroppedCalls(dropped []turnActionDocument) []droppedCall {
	calls := []droppedCall{}
	indexByKey := map[string]int{}
	for _, action := range dropped {
		key := canonicalToolCallKey(action.ToolName, action.ToolInput)
		if index, isSeen := indexByKey[key]; isSeen {
			calls[index].count++
			continue
		}
		indexByKey[key] = len(calls)
		calls = append(calls, droppedCall{text: droppedCallText(action), count: 1})
	}
	return calls
}

func droppedCallText(action turnActionDocument) string {
	if action.Action != "continue" {
		return action.Action + " " + strconv.Quote(strings.TrimSpace(action.Message))
	}
	return action.ToolName + " " + toolCallArguments(action.ToolInput)
}

func repetitionSuffix(count int) string {
	if count == 1 {
		return ""
	}
	return fmt.Sprintf(" (repeated %d times)", count)
}
