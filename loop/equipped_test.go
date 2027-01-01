package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func equippedObservation(observationID string, equipped agentcontract.EquippedTools) turnObservation {
	return turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: observationID},
		Action:         "continue",
		Tool:           toolcontract.EquipToolName,
		Output:         toolcontract.ToolOutput{Data: json.RawMessage(marshalEventBody(equipped))},
	}
}

func selectedToolsNamed(toolNames ...string) []agentcontract.SelectedTool {
	selected := []agentcontract.SelectedTool{}
	for _, toolName := range toolNames {
		selected = append(selected, agentcontract.SelectedTool{Name: toolName})
	}
	return selected
}

func numberedNames(prefix string, count int) []string {
	names := []string{}
	for index := range count {
		names = append(names, fmt.Sprintf("%s_%d", prefix, index))
	}
	return names
}

func TestEverythingEquipFindsIsCallableHoweverMuchTheTurnStartedWith(t *testing.T) {
	startingToolNames, foundToolNames := numberedNames("starting", 12), numberedNames("found", 6)
	toolSet := testToolSet(append(append(testBuiltInToolNames(), startingToolNames...), foundToolNames...))
	state := agentTaskState{Observations: []turnObservation{equippedObservation("obs-001", agentcontract.EquippedTools{SelectedTools: selectedToolsNamed(foundToolNames...)})}}
	request := requestWithStepWorkingSetTools(AgentTurnRequest{ToolSet: toolSet, PinnedToolNames: startingToolNames}, state)

	describedToolSet, _ := toolSetForAgentTurn(toolSet, InstructionBundle{}, agentRequestFromTurnRequest(request), OutcomeContract{}, startingToolNames, state.Observations)

	for _, toolName := range append(startingToolNames, foundToolNames...) {
		if !describedToolSet.IsAllowed(toolName) {
			t.Fatalf("a tool the turn was told it can call is not callable: %s", toolName)
		}
	}
}

func TestAFailedEquipFindsNothing(t *testing.T) {
	failed := equippedObservation("obs-001", agentcontract.EquippedTools{SelectedTools: selectedToolsNamed("task_delete")})
	failed.Failure = &toolcontract.ToolFailure{Kind: toolcontract.FailureInvalidInput}

	if toolNames := equippedToolNames([]turnObservation{failed}); len(toolNames) != 0 {
		t.Fatalf("expected a failed call to find nothing, got %v", toolNames)
	}
}

func TestASkillEquipFindsIsReadOnceAndOnlyThatSkill(t *testing.T) {
	observation := equippedObservation("obs-001", agentcontract.EquippedTools{SelectedSkills: []agentcontract.SelectedSkill{{Name: "messages"}}})
	state := &agentTaskState{
		Request:      AgentTurnRequest{AvailableSkills: append(skillsUsing("channel_list", "messages"), skillsUsing("event_list", "calendar")...)},
		Observations: []turnObservation{observation},
	}

	reading, isNew := state.readEquippedSkills(t.Context(), []turnObservation{observation})

	if !isNew || !strings.Contains(reading.ContentText(), "BODY OF messages") || strings.Contains(reading.ContentText(), "BODY OF calendar") {
		t.Fatalf("expected the found skill and no other, got %q", reading.ContentText())
	}
	if lastObservationText(state.Observations) != reading.ContentText() {
		t.Fatal("expected the model to read the skill on its next step")
	}
	if _, isReadAgain := state.readEquippedSkills(t.Context(), []turnObservation{observation}); isReadAgain {
		t.Fatal("a skill already read is not read twice")
	}
}

func TestSkillsTooLongToReadTogetherAreNamedInsteadOfDropped(t *testing.T) {
	skills := []SkillInstruction{}
	for _, name := range numberedNames("skill", 4) {
		skills = append(skills, SkillInstruction{Name: name, Description: "about " + name, Prompt: strings.Repeat("x", toolResultContextLimit/3)})
	}

	bundle := instructionBundleWithJudgedSkills(t.Context(), InstructionBundle{Skills: skills}, AgentRequest{ToolSet: testToolSet([]string{"bash"})}, numberedNames("skill", 4))

	if len(bundle.SkillPrompt) > toolResultContextLimit+5000 {
		t.Fatalf("expected the text within its limit, got %d bytes", len(bundle.SkillPrompt))
	}
	if !strings.Contains(bundle.SkillPrompt, "- skill_3: about skill_3") {
		t.Fatal("a skill that fits the request and was left out has to be named, or nobody can go and read it")
	}
}

func TestToolsPastTheLimitAreNamedAndKeptCallable(t *testing.T) {
	toolNames := numberedNames("wide", 5)
	toolSet := testToolSet(testBuiltInToolNames())
	for _, toolName := range toolNames {
		registerTestTool(toolSet, toolcontract.ToolDefinition{Name: toolName, Description: strings.Repeat("y", toolResultContextLimit/3+1)}, nil)
	}

	describedToolSet, exposure := toolSetForAgentTurn(toolSet, InstructionBundle{}, AgentRequest{PinnedToolNames: toolNames}, OutcomeContract{}, nil, nil)

	if !slices.Equal(exposure.UndescribedToolIDs, []string{"wide_2", "wide_3", "wide_4"}) {
		t.Fatalf("expected the likeliest to be written out and the rest to be named, got %v", exposure.UndescribedToolIDs)
	}
	if describedToolSet.IsAllowed("wide_4") || !describedToolSet.CanExpose("wide_4") {
		t.Fatal("expected a tool past the limit to be left out of the text and still be reachable")
	}
	if text := undescribedToolsText(exposure.UndescribedToolIDs); !strings.Contains(text, "wide_2, wide_3, wide_4") {
		t.Fatalf("expected the model to be told, got %q", text)
	}
}

func TestATurnNearItsLimitWithNothingToDeliverKeepsTheToolsItHad(t *testing.T) {
	services := newTurnRunnerTestServices(&sequenceLanguageModel{}, TurnOptions{MaxIterationCount: 10, MaxToolCallCount: 10})
	toolSet := testToolSet(append(testBuiltInToolNames(), append(numberedNames("chosen", 2), numberedNames("other", 50)...)...))
	request := AgentTurnRequest{ToolSet: toolSet, PinnedToolNames: numberedNames("chosen", 2)}

	stepRequest := services.runner.requestForStep(context.Background(), request, &agentTaskState{IterationCount: 10})

	if !stepRequest.ToolSet.IsAllowed("chosen_1") || stepRequest.ToolSet.IsAllowed("other_1") {
		t.Fatalf("running low on steps is no reason to write out the whole catalog, got %v", stepRequest.ToolSet.ListToolNames())
	}
}

func TestTheCapabilitiesTextStaysShortWithThousandsOfSkills(t *testing.T) {
	skills := []SkillInstruction{}
	for _, name := range numberedNames("an-installed-skill", 5000) {
		skills = append(skills, SkillInstruction{Name: name})
	}

	text := capabilitiesInstructionBody(AgentTurnRequest{ToolSet: testToolSet([]string{"bash"}), AvailableSkills: skills})

	if len(text) > capabilityTextByteLimit+500 || !strings.Contains(text, "more") {
		t.Fatalf("expected a bounded list that says how many it leaves out, got %d bytes", len(text))
	}
}
