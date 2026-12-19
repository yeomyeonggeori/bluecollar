package loop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func TestATurnInAThreadContinuesTheThreadAsItsConversation(t *testing.T) {
	now := time.Date(2026, time.December, 19, 9, 0, 0, 0, time.UTC)
	secondTurn := sessionTurnRequest("테스트 중이야", now)
	secondTurn.VisibleContext = threadSoFar("hello", "안녕하십니까, 샘플 님.")
	thirdTurn := sessionTurnRequest("왜 또 인사해?", now.Add(time.Minute))
	thirdTurn.VisibleContext = threadSoFar("hello", "안녕하십니까, 샘플 님.", "테스트 중이야", "확인했습니다.")

	secondMessages := actionMessagesOfTurn(t, secondTurn, immediateReplyRouting(agentcontract.ExpectedToolCountNone))
	thirdMessages := actionMessagesOfTurn(t, thirdTurn, immediateReplyRouting(agentcontract.ExpectedToolCountNone))

	if roles := rolesOf(thirdMessages); strings.Join(roles[:5], ",") != "system,user,assistant,user,assistant" {
		t.Fatalf("the thread so far is the conversation, each message a turn by whoever wrote it, got %v", roles)
	}
	if thirdMessages[2].Content != "안녕하십니까, 샘플 님." {
		t.Fatalf("the agent reads its own earlier reply as its own turn, got %q", thirdMessages[2].Content)
	}
	if encoded(secondMessages[:3]) != encoded(thirdMessages[:3]) {
		t.Fatalf("a turn that only adds to the thread must repeat the earlier turns byte for byte, or nothing is served from cache.\nsecond: %s\nthird:  %s", encoded(secondMessages[:3]), encoded(thirdMessages[:3]))
	}
	for _, message := range thirdMessages[5:] {
		if strings.Contains(message.Content, "안녕하십니까, 샘플 님.") {
			t.Fatalf("a reply carried as a turn and again in the turn's context reaches the model twice:\n%s", message.Content)
		}
	}
}

func threadSoFar(texts ...string) VisibleContext {
	messages := []agentcontract.VisibleContextMessage{}
	for index, text := range texts {
		isFromTheAgent := index%2 == 1
		speaker := "이샘플"
		if isFromTheAgent {
			speaker = "김인턴"
		}
		messages = append(messages, agentcontract.VisibleContextMessage{Speaker: speaker, Text: text, IsFromTheAgent: isFromTheAgent})
	}
	return VisibleContext{Messages: messages, MessagesContinueThisExchange: true}
}

func rolesOf(messages []model.Message) []string {
	roles := []string{}
	for _, message := range messages {
		roles = append(roles, message.Role)
	}
	return roles
}

func encoded(messages []model.Message) string {
	document, _ := json.Marshal(messages)
	return string(document)
}
