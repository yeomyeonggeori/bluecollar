package loop

import (
	"encoding/json"
	"os"
	"testing"
)

func TestProtocolAgentMessageFixtureMatchesAgentMessage(t *testing.T) {
	var message AgentMessage
	if errorValue := json.Unmarshal(protocolAgentFixtures(t, "agent-message")[0], &message); errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(message.Parts) != 2 || message.Parts[1].File == nil {
		t.Fatalf("unexpected agent message fixture: %#v", message)
	}
	if message.Parts[1].Source.MessageID != "message-1" {
		t.Fatalf("agent message fixture lost source identity: %#v", message.Parts[1].Source)
	}
}

func protocolAgentFixtures(t *testing.T, fixtureName string) []json.RawMessage {
	t.Helper()
	documentBytes, errorValue := os.ReadFile("testdata/protocol-fixtures.json")
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	var fixtures map[string][]json.RawMessage
	if errorValue := json.Unmarshal(documentBytes, &fixtures); errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(fixtures[fixtureName]) == 0 {
		t.Fatalf("expected at least one %s fixture", fixtureName)
	}
	return fixtures[fixtureName]
}
