package loop

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestTheHostInstructionReachesTheSystemMessageAndNotTheRequest(t *testing.T) {
	replyLanguageModel := &sequenceLanguageModel{contents: []string{finishMessageDocument("안녕하십니까.")}}
	services := newKernelIntakeTestServices(replyLanguageModel, &sequenceLanguageModel{})

	result, errorValue := services.kernel.RunPlannedTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            "테스트 중이야",
		HostInstruction:   "Call them 샘플 님.",
		ToolSet:           newTestToolSet(testBuiltInToolNames()),
	}, immediateReplyRouting(agentcontract.ExpectedToolCountNone))
	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusCompleted {
		t.Fatalf("expected the turn answered, got %v %+v", errorValue, result.TaskRun)
	}

	systemText, userText := actionMessageTextsByRole(replyLanguageModel)
	if !strings.Contains(systemText, "Call them 샘플 님.") {
		t.Fatalf("the requester's address and tone are told to the model only through the host instruction, and it was dropped:\n%s", systemText)
	}
	if strings.Contains(userText, "Call them 샘플 님.") {
		t.Fatalf("the host instruction read as the person's words makes the agent greet them every turn:\n%s", userText)
	}
}

func actionMessageTextsByRole(languageModel *sequenceLanguageModel) (string, string) {
	systemTexts, userTexts := []string{}, []string{}
	for _, request := range languageModel.requests {
		if request.StructuredOutputSchema.Name != "bluecollar_agent_turn_action" {
			continue
		}
		for _, message := range request.Messages {
			text := message.Content
			for _, part := range message.Parts {
				text += part.Text
			}
			if message.Role == "system" {
				systemTexts = append(systemTexts, text)
			}
			if message.Role == "user" {
				userTexts = append(userTexts, text)
			}
		}
	}
	return strings.Join(systemTexts, "\n"), strings.Join(userTexts, "\n")
}
