package loop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestAQuestionAskedWithACardCarriesTheCardToAskInput(t *testing.T) {
	card := "root = Card(Column([note, send]))\nnote = TextField(\"메모\", $/note)\nsend = Button(Text(\"보내기\"), action=Event(\"send_note\", {note: $/note}))"
	reply, _ := json.Marshal(map[string]any{"action": "reply", "expectsAnswer": true, "message": "메모를 남겨 주세요.", "card": card})
	languageModel := &sequenceLanguageModel{contents: []string{string(reply)}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 4})
	toolRegistry := newTestToolSet([]string{toolcontract.AskInputToolName})
	var asked map[string]any
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: toolcontract.AskInputToolName, Visibility: toolcontract.ToolVisibilityInternal}, func(toolContext context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		_ = json.Unmarshal(invocation.Input, &asked)
		services.taskRunService.PauseTaskRun(TaskRunIDFromContext(toolContext), agentcontract.TaskStatusWaitingUserInput, "메모를 남겨 주세요.")
		return testToolSuccess(`{"kind":"ask_input"}`), nil
	})

	_, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            "메모 받아줘",
		ToolSet:           toolRegistry,
	})

	if errorValue != nil {
		t.Fatalf("expected the question to pause the run: %v", errorValue)
	}
	if asked["card"] != card || asked["question"] != "메모를 남겨 주세요." {
		t.Fatalf("expected the card the model wrote to reach ask_input as written, got %+v", asked)
	}
	if _, hasChoices := asked["choices"]; hasChoices {
		t.Fatalf("a card question carries no choices of its own, got %+v", asked)
	}
}

func TestTheReplyActionOffersACardThatCanBeLeftOut(t *testing.T) {
	properties := replyActionSchemaWithOptions(false, toolcontract.ToolDefinition{}, false)["properties"].(map[string]any)
	card, isOffered := properties["card"].(map[string]any)
	cardTypes, _ := card["type"].([]string)
	if !isOffered || len(cardTypes) != 2 || cardTypes[0] != "string" || cardTypes[1] != "null" {
		t.Fatalf("expected the reply action to take a card as one string or null, so a strict schema never makes the model write one, got %+v", properties["card"])
	}
}

func TestAQuestionWithChoicesAndNoCardAsksWithTheChoices(t *testing.T) {
	reply := `{"action":"reply","expectsAnswer":true,"message":"점심 뭐 드실래요?","choices":["한식","양식"],"card":null}`
	languageModel := &sequenceLanguageModel{contents: []string{reply}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 4})
	toolRegistry := newTestToolSet([]string{toolcontract.AskInputToolName})
	var asked map[string]any
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: toolcontract.AskInputToolName, Visibility: toolcontract.ToolVisibilityInternal}, func(toolContext context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		_ = json.Unmarshal(invocation.Input, &asked)
		services.taskRunService.PauseTaskRun(TaskRunIDFromContext(toolContext), agentcontract.TaskStatusWaitingUserInput, "점심 뭐 드실래요?")
		return testToolSuccess(`{"kind":"ask_input"}`), nil
	})

	_, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            "점심 물어봐줘",
		ToolSet:           toolRegistry,
	})

	if errorValue != nil {
		t.Fatalf("expected the question to pause the run: %v", errorValue)
	}
	if _, hasCard := asked["card"]; hasCard {
		t.Fatalf("a card left out reaches ask_input as no card at all, got %+v", asked)
	}
	choices, _ := asked["choices"].([]any)
	if len(choices) != 2 {
		t.Fatalf("expected the two choices to reach ask_input, got %+v", asked)
	}
}
