package loop

import (
	"context"
	"slices"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/turnstream"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const alphaToolCall = `{"action":"continue","toolName":"alpha","toolInput":{}}`

func collectTurnEvents(turnStream *turnstream.Stream) []turnstream.Event {
	collected := []turnstream.Event{}
	for turnEvent := range turnStream.Events {
		collected = append(collected, turnEvent)
	}
	return collected
}

func TestStreamTurnEmitsOrderedProgressBeforeTheResult(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"action":"reply","final":false,"message":"first reply"}`,
		alphaToolCall,
		finishMessageDocument("last reply"),
	}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{RecoveryBudget: exhaustedRecoveryBudgetForTest()})
	toolRegistry := newTestCapabilityToolSet([]string{"alpha"})
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: "alpha"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("alpha result"), nil
	})

	turnStream := turnstream.New(services.runner, services.taskRunService).StreamTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "do it",
		ToolSet:          toolRegistry,
		PinnedToolNames:  toolRegistry.ListToolNames(),
		CheckpointSender: func(context.Context, AgentCheckpoint) error { return nil },
	})
	collected := collectTurnEvents(turnStream)

	replyIndex := indexOfTurnEventKind(collected, turnstream.EventReply)
	toolIndex := indexOfTurnEventKind(collected, turnstream.EventTool)
	if replyIndex < 0 || toolIndex < 0 {
		t.Fatalf("expected reply and tool events, got %v", collected)
	}
	if replyIndex >= toolIndex {
		t.Fatalf("expected reply before tool, got reply=%d tool=%d", replyIndex, toolIndex)
	}
	if collected[replyIndex].Message != "first reply" {
		t.Fatalf("expected reply message, got %q", collected[replyIndex].Message)
	}
	if collected[toolIndex].ToolName != "alpha" {
		t.Fatalf("expected tool name alpha, got %q", collected[toolIndex].ToolName)
	}
	turnResult, errorValue := turnStream.Result()
	if errorValue != nil {
		t.Fatalf("expected the turn to finish: %v", errorValue)
	}
	if turnResult.FinishMessage != "last reply" {
		t.Fatalf("expected the finished turn to carry its message, got %q", turnResult.FinishMessage)
	}
}

func TestAFloodOfProgressNeverCostsTheTurnItsResult(t *testing.T) {
	contents := []string{}
	for index := 0; index < 64*2; index++ {
		contents = append(contents, alphaToolCall)
	}
	contents = append(contents, finishMessageDocument("survived the flood"))
	services := newTurnRunnerTestServices(&sequenceLanguageModel{contents: contents}, TurnOptions{RecoveryBudget: exhaustedRecoveryBudgetForTest()})

	turnStream := turnstream.New(services.runner, services.taskRunService).StreamTurn(context.Background(), turnRequestWithTool(services))
	turnResult, errorValue := turnStream.Result()
	if errorValue != nil {
		t.Fatalf("expected the turn to finish: %v", errorValue)
	}
	if turnResult.TaskRun.TaskRunID == "" {
		t.Fatal("expected the finished turn to come back even when its progress overflowed, because an empty result reads exactly like a clean success")
	}
}

func TestStreamTurnPersistsSameEventsAsRunTurn(t *testing.T) {
	script := []string{
		alphaToolCall,
		finishMessageDocument("done"),
	}

	runTurnServices := newTurnRunnerTestServices(&sequenceLanguageModel{contents: append([]string{}, script...)}, TurnOptions{RecoveryBudget: exhaustedRecoveryBudgetForTest()})
	runTurnServices.runner.RunTurn(context.Background(), turnRequestWithTool(runTurnServices))
	runTurnNames := taskEventNames(runTurnServices.taskEventService.ListTaskEvent(onlyTaskRunID(runTurnServices.taskRunService)))

	streamServices := newTurnRunnerTestServices(&sequenceLanguageModel{contents: append([]string{}, script...)}, TurnOptions{RecoveryBudget: exhaustedRecoveryBudgetForTest()})
	collectTurnEvents(turnstream.New(streamServices.runner, streamServices.taskRunService).StreamTurn(context.Background(), turnRequestWithTool(streamServices)))
	streamNames := taskEventNames(streamServices.taskEventService.ListTaskEvent(onlyTaskRunID(streamServices.taskRunService)))

	if !equalStringSlices(eventsInTurnOrder(runTurnNames), eventsInTurnOrder(streamNames)) {
		t.Fatalf("observer changed persisted events:\n run-turn: %v\n stream:   %v", runTurnNames, streamNames)
	}
	for _, concurrentName := range concurrentlyRecordedEventNames {
		if countOf(runTurnNames, concurrentName) != countOf(streamNames, concurrentName) {
			t.Fatalf("observer changed how many %s events were persisted:\n run-turn: %v\n stream:   %v", concurrentName, runTurnNames, streamNames)
		}
	}
}

var concurrentlyRecordedEventNames = []string{"completion.expected_changes", "llm.call"}

func eventsInTurnOrder(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return slices.Contains(concurrentlyRecordedEventNames, name)
	})
}

func countOf(names []string, wanted string) int {
	count := 0
	for _, name := range names {
		if name == wanted {
			count++
		}
	}
	return count
}

func TestStreamTurnAbandonedConsumerDoesNotPanic(t *testing.T) {
	contents := []string{}
	for index := 0; index < 64*2; index++ {
		contents = append(contents, alphaToolCall)
	}
	contents = append(contents, finishMessageDocument("end"))
	languageModel := &sequenceLanguageModel{contents: contents}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{RecoveryBudget: exhaustedRecoveryBudgetForTest()})
	toolRegistry := newTestCapabilityToolSet([]string{"alpha"})
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: "alpha"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("alpha result"), nil
	})

	turnStream := turnstream.New(services.runner, services.taskRunService).StreamTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "do it",
		ToolSet:          toolRegistry,
		PinnedToolNames:  toolRegistry.ListToolNames(),
		CheckpointSender: func(context.Context, AgentCheckpoint) error { return nil },
	})
	for range turnStream.Events {
		break
	}
	for range turnStream.Events {
	}
	turnStream.Result()
}

func turnRequestWithTool(services turnRunnerTestServices) AgentTurnRequest {
	return AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "do it",
		ToolSet:          toolRegistryWithAlpha(),
		CheckpointSender: func(context.Context, AgentCheckpoint) error { return nil },
	}
}

func toolRegistryWithAlpha() *toolcontract.ToolSet {
	toolRegistry := newTestCapabilityToolSet([]string{"alpha"})
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: "alpha"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("alpha result"), nil
	})
	return toolRegistry
}

func indexOfTurnEventKind(turnEvents []turnstream.Event, kind turnstream.EventKind) int {
	for index, turnEvent := range turnEvents {
		if turnEvent.Kind == kind {
			return index
		}
	}
	return -1
}

func taskEventNames(taskEvents []agentcontract.TaskEvent) []string {
	names := make([]string, len(taskEvents))
	for index, taskEvent := range taskEvents {
		names[index] = taskEvent.Name
	}
	return names
}

func onlyTaskRunID(taskRunService *taskstate.TaskRunService) string {
	taskRuns := taskRunService.ListTaskRun()
	if len(taskRuns) != 1 {
		return ""
	}
	return taskRuns[0].TaskRunID
}

func equalStringSlices(left []string, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
