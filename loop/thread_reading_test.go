package loop

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type interruptedLanguageModel struct {
	*sequenceLanguageModel
	whileAnswering func(call int)
	calls          int
}

func (languageModel *interruptedLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	languageModel.calls++
	languageModel.whileAnswering(languageModel.calls)
	return languageModel.sequenceLanguageModel.GenerateChatCompletion(ctx, request)
}

func writeInTheThread(taskEventService *taskstate.TaskEventService, taskRunID string, messageID string, text string) {
	taskEventService.AppendTaskEvent(taskRunID, agentcontract.TaskEventAgentSteerReceived, marshalEventBody(map[string]string{"messageID": messageID, "instruction": text}))
}

func TestAMessageWrittenWhileTheAnswerIsBeingWrittenIsReadBeforeTheTurnEnds(t *testing.T) {
	languageModel := &interruptedLanguageModel{sequenceLanguageModel: &sequenceLanguageModel{contents: []string{
		finishMessageDocument("PDF로 만들었습니다."),
		finishMessageDocument("HTML로 바꿨습니다."),
	}}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 5})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "보고서를 써 줘")
	languageModel.whileAnswering = func(call int) {
		if call == 1 {
			writeInTheThread(services.taskEventService, taskRun.TaskRunID, "message-2", "PDF 말고 HTML로 해 줘")
		}
	}

	result, errorValue := services.runner.RunTurn(context.Background(), requestInTheThread(taskRun.TaskRunID, newTestToolSet(nil)))

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if result.FinishMessage != "HTML로 바꿨습니다." {
		t.Fatalf("the turn ended on %q without reading what the person wrote meanwhile", result.FinishMessage)
	}
}

func requestInTheThread(taskRunID string, toolSet *toolcontract.ToolSet) AgentTurnRequest {
	return AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ExistingTaskRunID: taskRunID,
		ConversationID:    "conversation-1",
		Prompt:            "보고서를 써 줘",
		ResponseLanguage:  "ko",
		ToolSet:           toolSet,
		PinnedToolNames:   toolSet.ListToolNames(),
	}
}

type thinkingLanguageModel struct {
	*sequenceLanguageModel
	isThinking chan struct{}
	wasCut     bool
}

func (languageModel *thinkingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if !languageModel.wasCut {
		close(languageModel.isThinking)
		select {
		case <-ctx.Done():
			languageModel.wasCut = true
			return model.ChatCompletionResponse{}, ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return languageModel.sequenceLanguageModel.GenerateChatCompletion(ctx, request)
}

func TestAMessageStopsTheThoughtItArrivesDuring(t *testing.T) {
	languageModel := &thinkingLanguageModel{
		sequenceLanguageModel: &sequenceLanguageModel{contents: []string{finishMessageDocument("그만두었습니다.")}},
		isThinking:            make(chan struct{}),
	}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 1})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "보고서를 써 줘")
	go func() {
		<-languageModel.isThinking
		writeInTheThread(services.taskEventService, taskRun.TaskRunID, "message-2", "그만해")
	}()

	result, errorValue := services.runner.RunTurn(context.Background(), requestInTheThread(taskRun.TaskRunID, newTestToolSet(nil)))

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !languageModel.wasCut || result.FinishMessage != "그만두었습니다." {
		t.Fatalf("the model kept thinking about the old request: cut=%v reply=%q", languageModel.wasCut, result.FinishMessage)
	}
	if !strings.Contains(joinMessageContent(languageModel.requests[0].Messages), "그만해") {
		t.Fatal("the model never saw what the person wrote")
	}
}

func TestCallsPlannedBeforeAMessageDoNotRunAfterIt(t *testing.T) {
	languageModel := &batchingLanguageModel{firstBatch: []model.ChatCompletionToolCall{
		nativeAgentActionToolCall("alpha", `{}`),
		nativeAgentActionToolCall("beta", `{}`),
	}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 5})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "보고서를 써 줘")
	ran := []string{}
	toolSet := newTestToolSet([]string{"alpha", "beta"})
	for _, name := range []string{"alpha", "beta"} {
		registerTestTool(toolSet, testToolDescriptor(name), func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			ran = append(ran, name)
			if name == "alpha" {
				writeInTheThread(services.taskEventService, taskRun.TaskRunID, "message-2", "beta는 하지 마")
			}
			return testToolSuccess(name + " result"), nil
		})
	}

	_, errorValue := services.runner.RunTurn(context.Background(), requestInTheThread(taskRun.TaskRunID, toolSet))

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !slices.Equal(ran, []string{"alpha"}) {
		t.Fatalf("a call planned before the message still ran: %v", ran)
	}
}

func TestWhatThePersonWroteSinceIsPartOfTheRequestTheFinishedWorkIsCheckedAgainst(t *testing.T) {
	request := threadMessage{Instruction: "보고서 말고 일정만 잡아 줘"}.addedTo(AgentTurnRequest{Prompt: "보고서를 써 줘"})

	asked := expectedChangesRequestText(request)

	if !strings.Contains(asked, "Latest message about it") || !strings.Contains(asked, "보고서 말고 일정만 잡아 줘") {
		t.Fatalf("the check still reads only the first request: %s", asked)
	}
}
