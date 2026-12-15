package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestTheModelResumedAfterAnApprovalReadsTheCallsTheHoldLeftBehind(t *testing.T) {
	heldCall := nativeAgentActionToolCall("calendar_delete", `{"eventHint":"event-1"}`)
	laterCall := nativeAgentActionToolCall("probe", `{"attempt":2}`)
	for name, calls := range map[string][]model.ChatCompletionToolCall{
		"held call first": {heldCall, laterCall},
		"held call later": {nativeAgentActionToolCall("probe", `{"attempt":0}`), heldCall, laterCall},
	} {
		t.Run(name, func(t *testing.T) {
			request := requestAfterApprovedHold(t, calls)
			if note := notRunNote(request, batchStoppedByTurnEnd); !strings.HasSuffix(note, "\n- probe {\"attempt\":2}\n</runtime>") {
				t.Fatalf("expected the resumed model to read only the call the hold left behind, got %q", note)
			}
		})
	}
}

func requestAfterApprovedHold(t *testing.T, calls []model.ChatCompletionToolCall) model.ChatCompletionRequest {
	t.Helper()
	languageModel := &batchingLanguageModel{firstBatch: calls}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 20, TaskLevel: TaskLevelMedium})
	toolSet := newTestCapabilityToolSet([]string{"probe", "calendar_delete"})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "calendar_delete", RequiresApproval: true}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("deleted"), nil
	})
	toolSet.UseToolCallGate(holdingToolCallGate{taskRunService: services.taskRunService, confirmation: "Delete this event?"})
	request := AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ExistingTaskRunID: services.taskRunService.CreateTaskRun("person-1", "conversation-1", "delete the event and check the rest").TaskRunID,
		ConversationID:    "conversation-1",
		Prompt:            "delete the event and check the rest",
		TaskLevel:         TaskLevelMedium,
		ToolSet:           toolSet,
		PinnedToolNames:   []string{"probe", "calendar_delete"},
	}
	paused, errorValue := services.runner.RunTurn(context.Background(), request)
	if errorValue != nil || paused.TaskRun.Status != agentcontract.TaskStatusWaitingApproval {
		t.Fatalf("expected the turn to wait for approval, got %s %v", paused.TaskRun.Status, errorValue)
	}
	request.CarriedOutCalls = []CarriedOutCall{{ToolName: "calendar_delete", ToolInput: json.RawMessage(`{"eventHint":"event-1"}`), Result: testToolSuccess("deleted")}}
	if _, errorValue = services.runner.RunTurn(context.Background(), request); errorValue != nil {
		t.Fatalf("expected the turn to resume: %v", errorValue)
	}
	return languageModel.lastRequest
}

func TestCallsAreLeftBehindOnlyUntilTheModelHasMovedPastThem(t *testing.T) {
	first := turnActionDocument{Action: "continue", ToolName: "probe", ToolInput: json.RawMessage(`{"attempt":0}`)}
	second := turnActionDocument{Action: "continue", ToolName: "probe", ToolInput: json.RawMessage(`{"attempt":1}`)}
	response := first
	response.BatchedActions = []turnActionDocument{second}
	responseEvent := agentcontract.TaskEvent{Name: agentcontract.TaskEventAgentAction, Body: marshalEventBody(response)}
	for name, following := range map[string]agentcontract.TaskEvent{
		"the call ran":                {Name: agentcontract.TaskEventAgentAction, Body: marshalEventBody(second)},
		"the model chose another":     {Name: agentcontract.TaskEventAgentAction, Body: marshalEventBody(turnActionDocument{Action: "reply", Message: "done"})},
		"a checkpoint carries it now": {Name: agentcontract.TaskEventAgentContextSummary},
	} {
		if leftBehind := callsLeftBehind([]agentcontract.TaskEvent{responseEvent, following}); len(leftBehind) != 0 {
			t.Errorf("%s: expected nothing left behind, got %+v", name, leftBehind)
		}
	}
}
