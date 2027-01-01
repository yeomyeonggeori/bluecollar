package loop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func TestTheSkillsATurnSelectsJoinTheTurnAndLeaveTheSessionAlone(t *testing.T) {
	now := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	plainTurn := weatherSkillTurnMessages(t, sessionTurnRequest("고마워", now), immediateReplyRouting(agentcontract.ExpectedToolCountNone))
	skilledTurn := weatherSkillTurnMessages(t, sessionTurnRequest("내일 서울 날씨 어때?", now), immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get"))

	if plainTurn[0].Content != skilledTurn[0].Content {
		t.Fatalf("a skill one turn selected rewrote the session's system message, and nothing after it is served from cache; plain:\n%s\n\nskilled:\n%s", plainTurn[0].Content, skilledTurn[0].Content)
	}
	skillBody := "Read the forecast with weather_get before answering."
	if !strings.Contains(turnContextOf(skilledTurn), skillBody) {
		t.Fatalf("the selected skill is told to the turn that selected it, got:\n%s", turnContextOf(skilledTurn))
	}
}

func TestEveryTurnOfASessionOffersTheSameToolsWhateverItsWorkNeeds(t *testing.T) {
	now := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	plainTurn := weatherSkillActionRequest(t, sessionTurnRequest("고마워", now), immediateReplyRouting(agentcontract.ExpectedToolCountNone))
	skilledTurn := weatherSkillActionRequest(t, sessionTurnRequest("내일 서울 날씨 어때?", now), immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get"))

	if plainTurn.StructuredOutputSchema.Document != skilledTurn.StructuredOutputSchema.Document {
		t.Fatalf("the tools sit ahead of every message, so a turn that offers different ones is served nothing from cache; plain:\n%s\n\nskilled:\n%s", plainTurn.StructuredOutputSchema.Document, skilledTurn.StructuredOutputSchema.Document)
	}
	if !strings.Contains(joinedMessageContent(skilledTurn.Messages), "\n- weather_get: ") {
		t.Fatalf("the tool a turn needs is offered through call, got:\n%s", joinedMessageContent(skilledTurn.Messages))
	}
	if strings.Contains(joinedMessageContent(plainTurn.Messages), "weather_get") {
		t.Fatalf("a turn that needs no domain tool is offered none, got:\n%s", joinedMessageContent(plainTurn.Messages))
	}
}

func weatherSkillTurnMessages(t *testing.T, request AgentTurnRequest, routing turnclassification.Routing) []model.Message {
	t.Helper()
	return weatherSkillActionRequest(t, request, routing).Messages
}

func weatherSkillActionRequest(t *testing.T, request AgentTurnRequest, routing turnclassification.Routing) model.StructuredResponseRequest {
	t.Helper()
	services, toolSet := weatherSkillKernel(t)
	replyLanguageModel := &sequenceLanguageModel{contents: []string{finishMessageDocument("네.")}}
	services.kernel.UseLanguageModelProvider(replyLanguageModel)
	request.ToolSet = toolSet
	request.SkipSkillSelection = false
	if _, errorValue := services.kernel.RunPlannedTurn(context.Background(), request, routing); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, structuredRequest := range replyLanguageModel.requests {
		if structuredRequest.StructuredOutputSchema.Name == agentActionSchemaName {
			return structuredRequest
		}
	}
	t.Fatal("the turn made no action call")
	return model.StructuredResponseRequest{}
}

func turnContextOf(messages []model.Message) string {
	for _, message := range messages {
		if message.Role == "user" && strings.HasPrefix(message.Content, runtimeTurnOpening+"context") {
			return message.Content
		}
	}
	return ""
}

func joinedMessageContent(messages []model.Message) string {
	parts := []string{}
	for _, message := range messages {
		parts = append(parts, message.Content)
	}
	return strings.Join(parts, "\n")
}
