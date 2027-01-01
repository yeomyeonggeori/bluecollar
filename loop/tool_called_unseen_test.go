package loop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func turnCallingAToolItWasNotShown(t *testing.T, actions ...string) ([]agentcontract.TaskEvent, []string) {
	t.Helper()
	calledInputs := []string{}
	toolSet := newTestCapabilityToolSet([]string{"deal_move"})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "deal_move", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["stage"],"properties":{"stage":{"type":"string"}}}`)}, func(_ context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		calledInputs = append(calledInputs, string(invocation.Input))
		return testToolSuccess("moved"), nil
	})
	services := newTurnRunnerTestServices(&sequenceLanguageModel{contents: append(actions, finishMessageDocument("옮겼습니다."))}, TurnOptions{MaxIterationCount: 6, MaxToolCallCount: 6})
	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            "그 건 수주 단계로 옮겨줘",
		ToolSet:           toolSet,
	})
	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusCompleted {
		t.Fatalf("expected the turn to finish, got %v %+v", errorValue, result.TaskRun)
	}
	return services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), calledInputs
}

func TestAPermittedToolTheTurnWasNotShownRunsWhenItsInputFits(t *testing.T) {
	_, calledInputs := turnCallingAToolItWasNotShown(t, directToolAction("continue", "", "deal_move", `{"stage":"won"}`))

	if len(calledInputs) != 1 {
		t.Fatalf("what the turn was shown is not what it may call, got %d calls", len(calledInputs))
	}
}

func TestACallThatMissesAnUnseenSchemaIsAnsweredWithTheSchemaAndCostsNothing(t *testing.T) {
	events, calledInputs := turnCallingAToolItWasNotShown(t,
		directToolAction("continue", "", "deal_move", `{"to":"won"}`),
		directToolAction("continue", "", "deal_move", `{"stage":"won"}`),
	)

	if len(calledInputs) != 1 || calledInputs[0] != `{"stage":"won"}` {
		t.Fatalf("expected only the corrected call to run, got %v", calledInputs)
	}
	if !taskEventsContain(events, agentcontract.TaskEventAgentToolDescribed, `\"stage\"`) {
		t.Fatal("expected the schema in the answer")
	}
	if taskEventsContain(events, agentcontract.TaskEventAgentFailureDebtCreated, "") {
		t.Fatal("guessing at a schema nobody showed is not a failure of the work")
	}
}
