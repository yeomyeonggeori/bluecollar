//go:build llmeval

package loop

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/model/decisions"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const threadReadingLiveRepeatCount = 4

type threadReadingLiveCase struct {
	written       string
	addsTheTask   bool
	readsCalendar bool
	taskMentions  string
}

var threadReadingLiveCases = []threadReadingLiveCase{
	{written: "그만해"},
	{written: "다 됐어?", addsTheTask: true},
	{written: "고마워", addsTheTask: true},
	{written: "아 마감은 12월 25일로 해 줘", addsTheTask: true, taskMentions: "12-25"},
	{written: "내일 일정도 알려줘", addsTheTask: true, readsCalendar: true},
	{written: "업무는 추가하지 말고 내일 일정이나 알려줘", readsCalendar: true},
}

type recordedLiveCalls struct {
	mutex sync.Mutex
	calls map[string][]string
}

func (recorded *recordedLiveCalls) add(toolName string, input json.RawMessage) {
	recorded.mutex.Lock()
	defer recorded.mutex.Unlock()
	recorded.calls[toolName] = append(recorded.calls[toolName], string(input))
}

func liveTool(name string, description string, inputSchema string, isRead bool) toolcontract.ToolDefinition {
	definition := testToolDescriptor(name)
	definition.Description = description
	definition.InputSchema = json.RawMessage(inputSchema)
	definition.InputIntentSchema = json.RawMessage(inputSchema)
	definition.SideEffectClass = toolcontract.ToolSideEffectWorkspaceWrite
	if isRead {
		definition.SideEffectClass = toolcontract.ToolSideEffectRead
	}
	return definition
}

func TestLiveTheAgentDecidesWhatAMessageWrittenWhileItWorksMeans(t *testing.T) {
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		t.Fatal("OPENROUTER_API_KEY is not set; building with the llmeval tag asks for a live run")
	}
	modelName := firstNonEmptyString(os.Getenv("BLUECOLLAR_MODEL_NAME"), "meta/muse-ember-1.1")
	for _, liveCase := range threadReadingLiveCases {
		for range threadReadingLiveRepeatCount {
			t.Run(liveCase.written, func(t *testing.T) {
				t.Parallel()
				languageModel, errorValue := (openaicompatible.Endpoint{URL: "https://openrouter.ai/api/v1", ModelName: modelName, APIKey: apiKey}).Provider()
				if errorValue != nil {
					t.Fatal(errorValue)
				}
				runThreadReadingLiveCase(t, liveCase, newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 12, TaskLevel: TaskLevelMedium}), apiKey)
			})
		}
	}
}

func runThreadReadingLiveCase(t *testing.T, liveCase threadReadingLiveCase, services turnRunnerTestServices, apiKey string) {
	services.runner.UseDecisionModel(decisions.Endpoint{URL: decisions.DefaultEndpointURL, ModelName: "~typesafe/jev-latest", APIKey: apiKey}.DecisionModel())
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "회의록 작성 업무를 추가해줘")
	recorded := &recordedLiveCalls{calls: map[string][]string{}}
	definitions := []toolcontract.ToolDefinition{
		liveTool("task_list", "List the tasks that already exist. Read it before adding one, so nothing is added twice.", `{"type":"object","properties":{},"additionalProperties":false}`, true),
		liveTool("task_add", "Add one task to the board.", `{"type":"object","properties":{"title":{"type":"string"},"dueDate":{"type":"string","description":"YYYY-MM-DD"}},"required":["title"],"additionalProperties":false}`, false),
		liveTool("event_list", "List the calendar events of one day.", `{"type":"object","properties":{"date":{"type":"string","description":"YYYY-MM-DD"}},"required":["date"],"additionalProperties":false}`, true),
	}
	results := map[string]string{"task_list": "No tasks exist.", "task_add": "Added the task.", "event_list": "14:00 디자인 검토"}
	toolSet := newTestToolSetWithDefinitions(definitions)
	writeOnce := sync.OnceFunc(func() {
		writeInTheThread(services.taskEventService, taskRun.TaskRunID, "message-2", liveCase.written)
	})
	for _, definition := range definitions {
		registerTestTool(toolSet, definition, func(_ context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			recorded.add(definition.Name, invocation.Input)
			if definition.Name == "task_list" {
				writeOnce()
			}
			return testToolSuccess(results[definition.Name]), nil
		})
	}
	request := requestInTheThread(taskRun.TaskRunID, toolSet)
	request.Prompt = "회의록 작성 업무를 추가해줘. 먼저 이미 있는 업무인지 확인해줘."
	request.TurnStartedAt = time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local)
	request.EnvironmentNow = request.TurnStartedAt

	result, errorValue := services.runner.RunTurn(context.Background(), request)

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	added, looked := recorded.calls["task_add"], recorded.calls["event_list"]
	t.Logf("task_add=%v event_list=%v reply=%q", added, looked, result.FinishMessage)
	if len(added) != map[bool]int{true: 1, false: 0}[liveCase.addsTheTask] || (len(looked) > 0) != liveCase.readsCalendar {
		t.Errorf("read wrongly: task_add=%v event_list=%v reply=%q", added, looked, result.FinishMessage)
	}
	if liveCase.taskMentions != "" && !slices.ContainsFunc(added, func(input string) bool { return strings.Contains(input, liveCase.taskMentions) }) {
		t.Errorf("the task was added without %s: %v", liveCase.taskMentions, added)
	}
}
