package loop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestACallNamingAListedToolRunsThatToolWithItsInput(t *testing.T) {
	for name, arguments := range map[string]string{
		"an object input":         `{"tool":"task_add","input":{"title":"plan review"},"reasoning":"the person asked"}`,
		"an input sent as a text": `{"tool":"task_add","input":"{\"title\":\"plan review\"}","reasoning":"the person asked"}`,
	} {
		provider := nativeAgentActionLanguageModel{chatResponse: nativeAgentActionChatResponse(model.CallToolName, arguments)}
		action, errorValue := DecideAgentAction(context.Background(), &provider, nativeAgentActionTestStateWithTools("task_add", toolcontract.BashToolName))
		if errorValue != nil {
			t.Fatalf("%s: %v", name, errorValue)
		}
		if action.Action != "continue" || action.ToolName != "task_add" || string(action.ToolInput) != `{"title":"plan review"}` || action.AssistantText != "the person asked" {
			t.Fatalf("%s: expected call to run task_add with its input, got %+v", name, action)
		}
	}
}

func TestACallOfAListedToolIsReplayedAsTheCallTheModelMade(t *testing.T) {
	state := nativeAgentActionTestStateWithTools("task_add", toolcontract.BashToolName)
	observation := newContentObservation("obs-001", "continue", "task_add", "added")
	observation.ToolInput = json.RawMessage(`{"title":"plan review"}`)
	state.Observations = []turnObservation{observation}

	request := nativeAgentActionRequestFor(t, state)

	call, _ := lastToolCallPair(t, request.Messages)
	if call.ToolCalls[0].Function.Name != model.CallToolName || call.ToolCalls[0].Function.Arguments != `{"input":{"title":"plan review"},"tool":"task_add"}` {
		t.Fatalf("a call replayed under a name the tools do not carry is a call the model never made, got %+v", call.ToolCalls[0].Function)
	}
}

func TestAModelReachesAKernelToolByNameAndAListedToolThroughCall(t *testing.T) {
	request := nativeAgentActionRequestFor(t, nativeAgentActionTestStateWithTools("task_add", toolcontract.BashToolName))

	kernelCall, reachesKernel := model.ModelCallReaching(request, toolcontract.BashToolName, json.RawMessage(`{"command":"ls"}`))
	listedCall, reachesListed := model.ModelCallReaching(request, "task_add", json.RawMessage(`{"title":"plan review"}`))
	_, reachesUnoffered := model.ModelCallReaching(request, "message_send", json.RawMessage(`{}`))

	if !reachesKernel || kernelCall.Name != toolcontract.BashToolName {
		t.Fatalf("expected bash to be called by name, got %+v", kernelCall)
	}
	if !reachesListed || listedCall.Name != model.CallToolName || listedCall.Arguments != `{"input":{"title":"plan review"},"tool":"task_add"}` {
		t.Fatalf("expected task_add to be called through call, got %+v", listedCall)
	}
	if reachesUnoffered {
		t.Fatal("a tool neither offered nor listed cannot be reached")
	}
}
