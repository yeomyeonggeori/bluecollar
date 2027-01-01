package loop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func foundToolObservation(observationID string, toolName string) turnObservation {
	return turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: observationID},
		Action:         "continue",
		Tool:           toolcontract.EquipToolName,
		Output: toolcontract.ToolOutput{
			Content: "Callable from your next step:\n- " + toolName,
			Data:    json.RawMessage(marshalEventBody(agentcontract.EquippedTools{SelectedTools: []agentcontract.SelectedTool{{Name: toolName}}})),
		},
	}
}

func stateWithFoundTool(decisions ...SkillSelectionDecision) *agentTaskState {
	return &agentTaskState{
		Request:      AgentTurnRequest{AvailableSkills: append(skillsUsing("channel_list", "messages"), skillsUsing("event_list", "calendar")...), SkillDecisions: decisions},
		Observations: []turnObservation{foundToolObservation("obs-001", "channel_list")},
	}
}

func TestAToolEquipFindsBringsTheSkillThatExplainsIt(t *testing.T) {
	state := stateWithFoundTool()

	reading, isNew := state.readSkillsOfFoundTools()

	if !isNew || !strings.Contains(reading.ContentText(), "BODY OF messages") || strings.Contains(reading.ContentText(), "BODY OF calendar") {
		t.Fatalf("expected the found tool's skill and no other, got %q", reading.ContentText())
	}
	if lastObservationText(state.Observations) != reading.ContentText() {
		t.Fatal("expected the model to read the skill on its next step")
	}
	if _, isReadAgain := state.readSkillsOfFoundTools(); isReadAgain {
		t.Fatal("a skill already read is not read twice")
	}
}

func TestASkillTheTurnStartedWithIsNotReadAgainWhenItsToolIsFound(t *testing.T) {
	state := stateWithFoundTool(SkillSelectionDecision{Name: "messages", Status: "selected"})

	if reading, isNew := state.readSkillsOfFoundTools(); isNew {
		t.Fatalf("expected nothing new to read, got %q", reading.ContentText())
	}
}
