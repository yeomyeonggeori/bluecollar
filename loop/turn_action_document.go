package loop

import "encoding/json"

type turnActionDocument struct {
	Action               string               `json:"action"`
	Message              string               `json:"message"`
	Attachments          []replyAttachment    `json:"attachments,omitempty"`
	ExpectsAnswer        bool                 `json:"expectsAnswer,omitempty"`
	Choices              []string             `json:"choices,omitempty"`
	Final                bool                 `json:"final,omitempty"`
	AssistantText        string               `json:"assistantText,omitempty"`
	ModelReasoning       string               `json:"modelReasoning,omitempty"`
	ModelReasoningField  string               `json:"modelReasoningField,omitempty"`
	ToolName             string               `json:"toolName"`
	ToolInput            json.RawMessage      `json:"toolInput"`
	Reason               string               `json:"reason"`
	FailureResolution    string               `json:"failureResolution"`
	GoalStatus           string               `json:"goalStatus"`
	GoalSatisfied        *bool                `json:"goalSatisfied"`
	HasRemainingWork     bool                 `json:"hasRemainingWork"`
	Instruction          string               `json:"instruction,omitempty"`
	ExpectedResult       string               `json:"expectedResult,omitempty"`
	ExecutionStateUpdate ExecutionState       `json:"executionStateUpdate"`
	BatchedActions       []turnActionDocument `json:"batchedActions,omitempty"`
}

type replyAttachment struct {
	Path     string `json:"path"`
	Filename string `json:"filename,omitempty"`
}

func takeBatchedAction(state *agentTaskState) (turnActionDocument, bool) {
	if len(state.PendingBatchedActions) == 0 {
		clearPendingBatchedToolExposure(state)
		return turnActionDocument{}, false
	}
	nextAction := state.PendingBatchedActions[0]
	state.PendingBatchedActions = state.PendingBatchedActions[1:]
	if len(state.PendingBatchedActions) == 0 {
		clearPendingBatchedToolExposure(state)
	}
	return nextAction, true
}

func (agentTurnRunner *AgentTurnRunner) rememberBatchedActions(taskRunID string, state *agentTaskState, actionDocument turnActionDocument, exposedToolNames []string, exposure ToolExposureEvent) {
	if reason, mustStop := batchStopReason(state.Observations); mustStop {
		state.PendingBatchedActions = append(state.PendingBatchedActions, actionDocument.BatchedActions...)
		agentTurnRunner.dropPendingBatchedActions(taskRunID, state, reason)
		return
	}
	batch, repeats := withoutRepeatedCalls(actionDocument)
	agentTurnRunner.recordCallsNotRun(taskRunID, state, repeats, batchSkippedRepeat)
	state.PendingBatchedActions = append(state.PendingBatchedActions, batch...)
	if len(batch) > 0 {
		state.PendingBatchedToolNames = append([]string{}, exposedToolNames...)
		state.PendingBatchedToolExposure = exposure
	}
}

func clearPendingBatchedToolExposure(state *agentTaskState) {
	state.PendingBatchedToolNames = nil
	state.PendingBatchedToolExposure = ToolExposureEvent{}
}

func clearPendingBatchedActions(state *agentTaskState) {
	state.PendingBatchedActions = nil
	clearPendingBatchedToolExposure(state)
}
