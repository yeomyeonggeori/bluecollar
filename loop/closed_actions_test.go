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

func markedMessageIndexes(messages []model.ChatCompletionMessage) []int {
	marked := []int{}
	for index, message := range messages {
		if message.EndsReusablePrefix {
			marked = append(marked, index)
		}
	}
	return marked
}

func messagesWithoutMarks(messages []model.ChatCompletionMessage) []model.ChatCompletionMessage {
	unmarked := append([]model.ChatCompletionMessage{}, messages...)
	for index := range unmarked {
		unmarked[index].EndsReusablePrefix = false
	}
	return unmarked
}

func spaciousTestState() agentTaskState {
	state := nativeAgentActionTestState()
	state.Options.MaxIterationCount = 100
	state.Options.MaxToolCallCount = 100
	return state
}

func refusedAttachmentState() agentTaskState {
	state := spaciousTestState()
	refusal := refusalObservation("obs-001")
	refusal.PolicyCode = "attachment_missing"
	state.Observations = []turnObservation{refusal}
	return state
}

func TestTheToolsAreTheSameWhateverTheTurnGoesThrough(t *testing.T) {
	fresh := spaciousTestState()
	failing := spaciousTestState()
	failing.Observations = []turnObservation{failedCalendarDeleteObservation("obs-001", "event")}
	expected := actionToolsDocument(t, actionToolsForState(t, fresh))

	for name, state := range map[string]agentTaskState{
		"an outstanding failure": failing,
		"a refused final reply":  refusedAttachmentState(),
		"wrapping up":            wrappingUpTestState(nativeAgentActionTestState()),
	} {
		if tools := actionToolsDocument(t, actionToolsForState(t, state)); tools != expected {
			t.Fatalf("%s changed the tools, which sit ahead of every message, so nothing is read from cache:\nexpected=%s\ngot=%s", name, expected, tools)
		}
	}
}

func controlActionResponse(name string, arguments string) model.ChatCompletionResponse {
	return model.ChatCompletionResponse{FinishReason: "tool_calls", Message: model.ChatCompletionMessage{Role: "assistant", ToolCalls: []model.ChatCompletionToolCall{{
		ID: "call-1", Type: "function", Function: model.ChatCompletionToolCallFunction{Name: name, Arguments: arguments},
	}}}}
}

const failArguments = `{"message":"I could not do it.","reason":"blocked","goalStatus":"blocked","executionStateUpdate":null,"reasoning":""}`

func parseInState(t *testing.T, state agentTaskState, response model.ChatCompletionResponse) (agentAction, error) {
	t.Helper()
	return parseNativeAgentActionResponse(response, nativeMenu{tools: actionToolsForState(t, state), closedActions: closedActionsFor(state)})
}

func TestFailIsRefusedUntilSomethingHasGoneWrong(t *testing.T) {
	if _, errorValue := parseInState(t, spaciousTestState(), controlActionResponse("fail", failArguments)); errorValue == nil || !strings.Contains(errorValue.Error(), "fail is closed") {
		t.Fatalf("a turn with budget it never spent was allowed to quit: %v", errorValue)
	}
	failing := spaciousTestState()
	failing.Observations = []turnObservation{failedCalendarDeleteObservation("obs-001", "event")}
	action, errorValue := parseInState(t, failing, controlActionResponse("fail", failArguments))
	if errorValue != nil || action.Action != "fail" {
		t.Fatalf("an outstanding failure has to be reportable, got %+v, %v", action, errorValue)
	}
	if !strings.Contains(trailingRuntimeState(t, failing), failOpenText) {
		t.Fatal("the model is not told that fail opened")
	}
}

func TestAReplyIsRefusedUntilTheMissingWorkIsDone(t *testing.T) {
	state := refusedAttachmentState()
	if _, errorValue := parseInState(t, state, controlActionResponse("reply", `{}`)); errorValue == nil || !strings.Contains(errorValue.Error(), "reply is closed") {
		t.Fatalf("the refused reply was accepted again with nothing done between: %v", errorValue)
	}
	if !strings.Contains(trailingRuntimeState(t, state), replyClosedReason) {
		t.Fatal("the model is not told that reply closed")
	}
}

func TestATurnWithNoToolsAlwaysHasAnActionLeft(t *testing.T) {
	state := refusedAttachmentState()
	state.Request.ToolSet = nil
	if closed := closedActionsFor(state); closed["reply"] != "" && closed["fail"] != "" {
		t.Fatalf("every action is closed: %v", closed)
	}
}

func TestARefusedFailIsAskedAgainOnTheSamePrefix(t *testing.T) {
	provider := &scriptedChatCompleter{responses: []model.ChatCompletionResponse{
		controlActionResponse("fail", failArguments),
		controlActionResponse(toolcontract.BashToolName, `{"command":"ls","reasoning":""}`),
	}}
	state := spaciousTestState()
	request := nativeAgentActionRequestFor(t, state)

	action, errorValue := decideAgentActionWithChat(context.Background(), provider, request, state)

	if errorValue != nil || action.ToolName != toolcontract.BashToolName {
		t.Fatalf("expected the turn to go on with a tool, got %+v, %v", action, errorValue)
	}
	first, _ := json.Marshal(provider.requests[0].Tools)
	second, _ := json.Marshal(provider.requests[1].Tools)
	if string(first) != string(second) {
		t.Fatal("the refusal changed the tools")
	}
}

type scriptedChatCompleter struct {
	responses []model.ChatCompletionResponse
	requests  []model.ChatCompletionRequest
}

func (completer *scriptedChatCompleter) GenerateChatCompletion(_ context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	completer.requests = append(completer.requests, request)
	return completer.responses[len(completer.requests)-1], nil
}

func TestThePersonsMessageStaysMarkedHoweverLongTheTurn(t *testing.T) {
	state := spaciousTestState()
	state.Request.VisibleContext = agentcontract.VisibleContext{}
	for index := range 80 {
		observation := newContentObservation(nextObservationID(index+1), "continue", toolcontract.BashToolName, "hello")
		observation.ToolInput = json.RawMessage(`{"command":"echo hello"}`)
		state.Observations = append(state.Observations, observation)
	}
	messages := nativeAgentActionRequestFor(t, state).Messages
	marked := markedMessageIndexes(messages)
	if len(marked) > 4 {
		t.Fatalf("a request writes at four marks at most, and the rest push out the ones that never change: %v", marked)
	}
	if !messages[2].EndsReusablePrefix || !strings.Contains(messages[2].Content, state.Request.Prompt) {
		t.Fatalf("the person's message is not marked, so a change after it is read from the system message on: %v", marked)
	}
}
