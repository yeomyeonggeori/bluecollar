package loop

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func newHybridKernelCapabilityToolSet(kernelToolNames []string, operationNames []string) *toolcontract.ToolSet {
	toolNames := append(append([]string{}, kernelToolNames...), operationNames...)
	toolSet := toolcontract.NewToolSet(toolNames)
	toolSet.AllowTestReplacement()
	for _, toolName := range toolNames {
		registerTestTool(toolSet, toolcontract.ToolDefinition{Name: toolName}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return testToolSuccess("ok"), nil
		})
	}
	return toolSet
}

func TestPlannedToolsDropRepeatedFileRead(t *testing.T) {
	observations := []turnObservation{
		newFailureObservation("obs-001", "policy", "file_read", "Already read tmp/deck/presentation.md lines 1-400.", toolcontract.FailurePolicyBlocked, toolcontract.FailureCodes.PolicyBlocked, "file_read_repeat"),
	}

	toolNames := filterExhaustedRecoveryToolNames([]string{"file_read", "bash", "file_deliver"}, observations)

	if stringSliceContains(toolNames, "file_read") {
		t.Fatalf("expected repeated file_read to be removed, got %+v", toolNames)
	}
	for _, toolName := range []string{"bash", "file_deliver"} {
		if !stringSliceContains(toolNames, toolName) {
			t.Fatalf("expected %s to remain available, got %+v", toolName, toolNames)
		}
	}
}

func TestSelectedSkillExposesDirectTools(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(), "task_add", "task_list"))
	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{{Name: "internkim-flow", ToolReferences: []string{"task_add", "task_list"}}},
		SkillDecisions: []SkillSelectionDecision{{Name: "internkim-flow", Status: "selected"}},
	}

	filteredToolSet, event := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{}, OutcomeContract{}, nil, nil)

	for _, toolName := range []string{"task_add", "task_list"} {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected selected skill tool %s, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
	if !sameStringSet(event.SelectedSkillToolIDs, []string{"task_add", "task_list"}) {
		t.Fatalf("expected selected skill event, got %+v", event)
	}
}

func TestTwoSelectedSkillsExposeBothWorkflows(t *testing.T) {
	flowToolNames := []string{"task_add", "task_list", "task_update", "task_delete"}
	calendarToolNames := []string{"calendar_add", "calendar_list", "calendar_update", "calendar_delete"}
	toolSet := testToolSet(append(append(testBuiltInToolNames(), flowToolNames...), calendarToolNames...))
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{Name: "internkim-flow", ToolReferences: flowToolNames},
			{Name: "calendar", ToolReferences: calendarToolNames},
		},
		SkillDecisions: []SkillSelectionDecision{
			{Name: "internkim-flow", Status: "selected"},
			{Name: "calendar", Status: "selected"},
		},
	}

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{}, OutcomeContract{}, nil, nil)

	expectedToolNames := append(append(testBuiltInToolNames(), flowToolNames...), calendarToolNames...)
	if !sameStringSet(filteredToolSet.ListToolNames(), expectedToolNames) {
		t.Fatalf("expected both selected skills' tools, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestRecoveryHintExposesAToolTheSelectedSkillDoesNotDeclare(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(), "task_add", "task_update"))
	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{{Name: "internkim-flow", ToolReferences: []string{"task_add"}}},
		SkillDecisions: []SkillSelectionDecision{{Name: "internkim-flow", Status: "selected"}},
	}
	observation := newFailureObservation("obs-001", "continue", "task_add", "retry with an existing task", toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, "invoke")
	observation.ToolInputKey = "task_add\x00{}"
	observation.Failure.RecoveryHints = []toolcontract.RecoveryHint{{ToolNames: []string{"task_update"}}}

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{}, OutcomeContract{}, nil, []turnObservation{observation})

	expectedToolNames := append(testBuiltInToolNames(), "task_add", "task_update")
	if !sameStringSet(filteredToolSet.ListToolNames(), expectedToolNames) {
		t.Fatalf("expected selected skill and recovery tools, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestAnImmediateReplyHoldsTheKernelToolsEveryTurnHolds(t *testing.T) {
	toolSet := testToolSet(testBuiltInToolNames())

	filteredToolSet, event := toolSetForAgentTurn(toolSet, InstructionBundle{}, AgentRequest{TaskShape: TaskShapeImmediateReply}, OutcomeContract{}, nil, nil)

	if !sameStringSet(filteredToolSet.ListToolNames(), testBuiltInToolNames()) {
		t.Fatalf("a reply that held fewer kernel tools than a work turn would send the session a different tool list, got %+v", filteredToolSet.ListToolNames())
	}
	if !sameStringSet(event.ExposedToolIDs, testBuiltInToolNames()) {
		t.Fatalf("expected the reply event to name the kernel tools, got %+v", event)
	}
}

func TestImmediateReplyWithPinnedToolExposesFullKernel(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(), "schedule_list"))

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, InstructionBundle{}, AgentRequest{TaskShape: TaskShapeImmediateReply, PinnedToolNames: []string{"schedule_list"}}, OutcomeContract{}, nil, nil)

	expectedToolNames := append(append([]string{}, testBuiltInToolNames()...), "schedule_list")
	if !sameStringSet(filteredToolSet.ListToolNames(), expectedToolNames) {
		t.Fatalf("expected full kernel with the pinned tool, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestFileRequirementWithAToollessSkillKeepsTheDocumentKernel(t *testing.T) {
	toolSet := testToolSet(testBuiltInToolNames())
	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{{Name: "document"}},
		SkillDecisions: []SkillSelectionDecision{{Name: "document", Status: "selected"}},
	}

	filteredToolSet, event := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{}, OutcomeContract{RequiredAttachmentSuffixes: []string{".docx"}}, nil, nil)

	if !sameStringSet(filteredToolSet.ListToolNames(), testBuiltInToolNames()) {
		t.Fatalf("expected document kernel fallback, got %+v", filteredToolSet.ListToolNames())
	}
	if len(event.SelectedSkillToolIDs) != 0 {
		t.Fatalf("expected a skill without tools to add none, got %+v", event)
	}
}

func TestInterleaveToolNameListsKeepsEverySkillRepresented(t *testing.T) {
	interleaved := interleaveToolNameLists([][]string{
		{"task_add", "task_list", "task_update"},
		{"calendar_add", "calendar_list"},
		{"message_send"},
	})

	expected := []string{"task_add", "calendar_add", "message_send", "task_list", "calendar_list", "task_update"}
	if len(interleaved) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, interleaved)
	}
	for index, toolName := range expected {
		if interleaved[index] != toolName {
			t.Fatalf("expected %v, got %v", expected, interleaved)
		}
	}
}

func TestCapabilityFailureRecoveryHintExposesAskInput(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(), "task_add", toolcontract.AskInputToolName))
	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{{Name: "internkim-flow", ToolReferences: []string{"task_add"}}},
		SkillDecisions: []SkillSelectionDecision{{Name: "internkim-flow", Status: "selected"}},
	}
	observation := newFailureObservation("obs-001", "continue", "task_add", "the name matches more than one person", toolcontract.FailureInteractionRequired, toolcontract.FailureCodes.InteractionRequired, "target_resolution")
	observation.ToolInputKey = "task_add\x00{\"participantPersonHints\":[\"샘플\"]}"
	observation.Failure.RecoveryHints = []toolcontract.RecoveryHint{{
		Action:    "ask_the_user_to_choose_a_candidate",
		ToolNames: []string{toolcontract.AskInputToolName},
	}}

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{}, OutcomeContract{}, nil, []turnObservation{observation})

	if !filteredToolSet.IsAllowed(toolcontract.AskInputToolName) {
		t.Fatalf("expected the recovery hint to expose ask_input, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestRegisteredToolNameCeilingSurvivesSkillReexposure(t *testing.T) {
	fullToolSet := testToolSet(append(testBuiltInToolNames(), "message_send", "calendar_add", "calendar_list"))
	ceilingToolSet := fullToolSet.WithRegisteredToolNamesLimitedTo([]string{"calendar_add", "calendar_list", "conversation_history"})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{Name: "mattermost", ToolReferences: []string{"message_send"}},
			{Name: "calendar", ToolReferences: []string{"calendar_add", "calendar_list"}},
		},
		SkillDecisions: []SkillSelectionDecision{
			{Name: "mattermost", Status: "selected"},
			{Name: "calendar", Status: "selected"},
		},
	}

	filteredToolSet, event := toolSetForAgentTurn(ceilingToolSet, instructionBundle, AgentRequest{}, OutcomeContract{}, nil, nil)

	for _, toolName := range []string{"message_send", toolcontract.BashToolName, toolcontract.WriteToolName} {
		if filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected %s to stay outside the ceiling, got %+v", toolName, filteredToolSet.ListToolNames())
		}
		if stringSliceContains(event.ExposedToolIDs, toolName) {
			t.Fatalf("expected %s to stay unexposed, got %+v", toolName, event.ExposedToolIDs)
		}
	}
	if !filteredToolSet.IsAllowed("calendar_add") {
		t.Fatalf("expected the ceiling tools to stay callable, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestRegisteredToolNameCeilingBlocksToolAcquisition(t *testing.T) {
	fullToolSet := testToolSet(append(testBuiltInToolNames(), "message_send", "calendar_add"))
	ceilingToolSet := fullToolSet.WithRegisteredToolNamesLimitedTo([]string{"calendar_add"})

	if ceilingToolSet.IsRegistered("message_send") {
		t.Fatalf("expected message_send to be unregistered so equip cannot acquire it")
	}
	if ceilingToolSet.CanExpose("message_send") {
		t.Fatalf("expected message_send to be unexposable under the ceiling")
	}
	widenedToolSet := ceilingToolSet.WithAdditionalAllowedToolNames([]string{"message_send"})
	if widenedToolSet.IsAllowed("message_send") {
		t.Fatalf("expected pinning to be unable to widen past the ceiling")
	}
}
