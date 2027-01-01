package loop

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func startedTestState(allowedToolNames ...string) agentTaskState {
	state := nativeAgentActionTestStateWithTools("task_add", "task_list", "message_send", toolcontract.BashToolName)
	state.StartingToolNames = []string{"task_add", "task_list"}
	state.Request.ToolSet = state.Request.ToolSet.WithAllowedToolNames(append(allowedToolNames, toolcontract.BashToolName))
	return state
}

func contextTurnOf(t *testing.T, state agentTaskState) string {
	t.Helper()
	for _, message := range nativeAgentActionRequestFor(t, state).Messages {
		if strings.HasPrefix(message.Content, runtimeTurnOpening+"context") {
			return message.Content
		}
	}
	t.Fatal("expected the request to carry a context turn")
	return ""
}

func TestTheToolsATurnStartsWithKeepTheirPlaceWhateverIsCallableLater(t *testing.T) {
	expected := contextTurnOf(t, startedTestState("task_add", "task_list"))
	if !strings.Contains(expected, "\n- task_add: ") || strings.Contains(expected, "message_send") {
		t.Fatalf("expected the starting tools ahead of the person's message, got %s", expected)
	}
	terminalOnly := startedTestState("task_add", "task_list")
	terminalOnly.Request.RestrictActionToTerminalOnly = true

	for name, state := range map[string]agentTaskState{
		"a tool that joined":     startedTestState("task_add", "task_list", "message_send"),
		"a tool that left":       startedTestState("task_add"),
		"no tool at all":         startedTestState(),
		"terminal actions alone": terminalOnly,
	} {
		if got := contextTurnOf(t, state); got != expected {
			t.Fatalf("%s rewrote the context ahead of the person's message:\nexpected=%s\ngot=%s", name, expected, got)
		}
	}
}

func TestTheStateSaysOnlyWhatChangedInTheTools(t *testing.T) {
	unchanged := listedToolsFor(startedTestState("task_add", "task_list"))
	if unchanged.changes != "" {
		t.Fatalf("the listed tools are paid in full again on every call: %s", unchanged.changes)
	}
	state := startedTestState("task_add", "message_send")
	trailing := trailingRuntimeState(t, state)
	if !strings.Contains(trailing, "\n- message_send: ") || strings.Contains(trailing, "\n- task_add: ") {
		t.Fatalf("expected only the tool that joined to be listed, got %s", trailing)
	}
	if !strings.Contains(trailing, model.ToolsNotCallableText([]string{"task_list"})) {
		t.Fatalf("the model is shown a tool it can no longer call: %s", trailing)
	}
	if toolNames := model.ToolNamesListedForCall(nativeAgentActionRequestFor(t, state).Messages); !slices.Equal(toolNames, []string{"task_add", "message_send"}) {
		t.Fatalf("expected the callable tools to be read back from the request, got %v", toolNames)
	}
}

func TestARestartListsTheToolsTheTurnStartedWith(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{MaxIterationCount: 10, MaxToolCallCount: 10})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "use a tool")
	before := startedTestState("task_add", "message_send")
	services.runner.recordStepWorkingSet(taskRun.TaskRunID, 4, before.Request, before)

	request := startedTestState("task_add", "message_send").Request
	request.IsRuntimeRestartResume = true
	restored, errorValue := agentTaskStateForTurn(t.Context(), request, services.runner.options, taskRun, services.taskRunService.ListTaskEvent(taskRun.TaskRunID), false)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	services.runner.requestForStep(context.Background(), request, &restored)

	if !slices.Equal(restored.StartingToolNames, before.StartingToolNames) {
		t.Fatalf("a restart lists other tools ahead of the person's message, and nothing after them is read from cache: %v", restored.StartingToolNames)
	}
	if contextTurnOf(t, restored) != contextTurnOf(t, before) {
		t.Fatal("the context changed across a restart")
	}
}

func TestALedgerWithoutStartingToolsStartsFromTheCallableOnes(t *testing.T) {
	events := []agentcontract.TaskEvent{{Name: agentcontract.TaskEventAgentStepWorkingSet, Body: `{"step":1}`}}
	if names := startingToolNamesFromTaskEvents(events); names != nil {
		t.Fatalf("expected no recorded tools, got %v", names)
	}
}
