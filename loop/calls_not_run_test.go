package loop

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestACallLeftBehindByAHeldCallReachesTheResumedRun(t *testing.T) {
	heldCall := nativeAgentActionToolCall("calendar_delete", `{"eventHint":"event-1"}`)
	for _, chain := range map[string][]model.ChatCompletionToolCall{
		"held call first":   {heldCall, nativeAgentActionToolCall("probe", `{"attempt":2}`)},
		"held call batched": {nativeAgentActionToolCall("probe", `{"attempt":0}`), heldCall, nativeAgentActionToolCall("probe", `{"attempt":2}`)},
	} {
		state := restoredStateAfterAHeldChain(t, chain)

		note := notRunObservationContent(state.Observations)
		if !strings.Contains(note, `probe {"attempt":2}`) {
			t.Fatalf("a run resumed after the hold read %q; the call its own response planned after the held one has to reach it as not run, or the plan is forgotten", note)
		}
	}
}

func TestANotRunNoteACheckpointKeepsIsRestoredOnce(t *testing.T) {
	note := notRunObservation("obs-2", []turnActionDocument{{Action: "continue", ToolName: "probe"}}, batchStoppedByFailure, maxSummaryTextLength)
	events := []agentcontract.TaskEvent{
		{TaskEventID: "event-1", Name: "tool.probe.result", Body: marshalEventBody(newContentObservation("obs-1", "continue", "probe", "found"))},
		{TaskEventID: "event-2", Name: agentcontract.TaskEventAgentCallsNotRun, Body: marshalEventBody(callsNotRunRecord{Reason: batchStoppedByFailure, CallCount: 1, Observation: note})},
	}
	checkpoint := summaryAccountingForCompactedObservations(TaskContextSummary{ObservationID: "obs-summary"}, TaskContextSummary{}, []turnObservation{note}, taskContextCompactionPlan{CompactedObservationIDs: []string{"obs-1"}}, events)

	restoredNotes := 0
	for _, observation := range observationsFromCheckpointAndTaskEvents(checkpoint, events) {
		if observation.Action == "not_run" {
			restoredNotes++
		}
	}
	if restoredNotes != 1 {
		t.Fatalf("expected the note the checkpoint kept to be restored once, got %d copies", restoredNotes)
	}
}

func restoredStateAfterAHeldChain(t *testing.T, chain []model.ChatCompletionToolCall) agentTaskState {
	t.Helper()
	languageModel := &batchingLanguageModel{firstBatch: chain}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 20, TaskLevel: TaskLevelMedium})
	toolSet := newTestCapabilityToolSet([]string{"probe", "calendar_delete"})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "calendar_delete", RequiresApproval: true}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("deleted"), nil
	})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "delete the event and check the rest")
	toolSet.UseToolCallGate(holdingToolCallGate{taskRunService: services.taskRunService, confirmation: "Delete this event?"})
	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ExistingTaskRunID: taskRun.TaskRunID,
		ConversationID:    "conversation-1",
		Prompt:            "delete the event and check the rest",
		TaskLevel:         TaskLevelMedium,
		ToolSet:           toolSet,
		PinnedToolNames:   []string{"probe", "calendar_delete"},
	})
	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusWaitingApproval {
		t.Fatalf("expected the turn to wait for approval, got %v %v", result.TaskRun.Status, errorValue)
	}
	state, errorValue := restoreAgentTaskState(AgentTurnRequest{}, TurnOptions{}, result.TaskRun, services.taskEventService.ListTaskEvent(taskRun.TaskRunID))
	if errorValue != nil {
		t.Fatalf("restore: %v", errorValue)
	}
	return state
}

func notRunObservationContent(observations []turnObservation) string {
	for _, observation := range observations {
		if observation.Action == "not_run" {
			return observation.Output.Content
		}
	}
	return "no not_run observation"
}
