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

func TestEveryTurnOfASessionOpensWithTheSameSystemMessage(t *testing.T) {
	firstTurn := sessionTurnRequest("안녕", time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC))
	secondTurn := sessionTurnRequest("내일 회의록 정리해줘", time.Date(2026, time.December, 19, 9, 7, 0, 0, time.UTC))
	secondTurn.MemoryFacts = []MemoryFact{{Content: "회의록은 ~/documents에 둔다"}}
	secondTurn.VisibleContext = VisibleContext{Messages: []agentcontract.VisibleContextMessage{{Speaker: "이샘플", Text: "안녕"}, {Speaker: "김인턴", Text: "안녕하십니까."}}}

	firstMessages := actionMessagesOfTurn(t, firstTurn, immediateReplyRouting(agentcontract.ExpectedToolCountNone))
	secondMessages := actionMessagesOfTurn(t, secondTurn, plannedWorkRouting())

	if firstMessages[0].Role != "system" || firstMessages[0].Content != secondMessages[0].Content {
		t.Fatalf("a system message that changes from turn to turn cannot be served from cache; first:\n%s\n\nsecond:\n%s", firstMessages[0].Content, secondMessages[0].Content)
	}
	if personWords := lastUserMessageText(secondMessages); personWords != "내일 회의록 정리해줘" {
		t.Fatalf("the person's message must reach the model as they wrote it, got %q", personWords)
	}
}

func sessionTurnRequest(prompt string, now time.Time) AgentTurnRequest {
	return AgentTurnRequest{
		RequesterIdentity:  RequesterIdentity{RequesterPersonID: "person-1", RequesterName: "이샘플", RequesterCallingName: "샘플 님"},
		AgentIdentity:      agentcontract.AgentIdentity{Name: "김인턴"},
		ConversationID:     "conversation-1",
		Prompt:             prompt,
		HostInstruction:    "Call them 샘플 님.",
		EnvironmentNow:     now,
		TurnStartedAt:      now,
		ToolSet:            newTestToolSet(testBuiltInToolNames()),
		SkipSkillSelection: true,
	}
}

func plannedWorkRouting() turnclassification.Routing {
	routing := immediateReplyRouting(agentcontract.ExpectedToolCountSeveral)
	routing.Decision.TaskShape = TaskShapeMaintenanceTask
	routing.Decision.TaskLevel = TaskLevelHigh
	return routing
}

func actionMessagesOfTurn(t *testing.T, request AgentTurnRequest, routing turnclassification.Routing) []model.Message {
	t.Helper()
	replyLanguageModel := &sequenceLanguageModel{contents: []string{finishMessageDocument("네.")}}
	services := newKernelIntakeTestServices(replyLanguageModel, &sequenceLanguageModel{})
	if _, errorValue := services.kernel.RunPlannedTurn(context.Background(), request, routing); errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, structuredRequest := range replyLanguageModel.requests {
		if structuredRequest.StructuredOutputSchema.Name == agentActionSchemaName {
			return structuredRequest.Messages
		}
	}
	t.Fatalf("the turn made no action call")
	return nil
}

func lastUserMessageText(messages []model.Message) string {
	for index := len(messages) - 1; index >= 0; index-- {
		if messages[index].Role == "user" && !strings.HasPrefix(messages[index].Content, runtimeTurnOpening) {
			return messages[index].Content
		}
	}
	return ""
}
