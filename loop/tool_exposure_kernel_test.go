package loop

import (
	"testing"
)

func TestToolExposureUsesKernelWithoutSelectedSkills(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(),
		"document_share",
		"document_share",
		"message_send",
	))

	filteredToolSet, event := toolSetForAgentTurn(toolSet, InstructionBundle{}, AgentRequest{Prompt: "create and share a document"}, OutcomeContract{}, nil, nil)

	if got := filteredToolSet.ListToolNames(); !sameStringSet(got, testBuiltInToolNames()) {
		t.Fatalf("expected fixed kernel tools, got %+v", got)
	}
	for _, hiddenToolName := range []string{"document_share", "document_share", "message_send"} {
		if filteredToolSet.IsAllowed(hiddenToolName) {
			t.Fatalf("expected non-kernel tool %s to be hidden, got %+v", hiddenToolName, filteredToolSet.ListToolNames())
		}
	}
	for _, kernelToolName := range []string{"file_read", "write", "edit", "file_preview", "image_read"} {
		if !filteredToolSet.IsAllowed(kernelToolName) {
			t.Fatalf("expected coding kernel tool %s to be exposed, got %+v", kernelToolName, filteredToolSet.ListToolNames())
		}
	}
	if len(event.PinnedGroupToolIDs) != 0 || len(event.SelectedSkillToolIDs) != 0 || len(event.UndescribedToolIDs) != 0 {
		t.Fatalf("expected nothing beyond the kernel tools on the record, got %+v", event)
	}
}

func TestToolExposureRequiresExplicitPinForImmediateReply(t *testing.T) {
	toolSet := testToolSet(append(testBuiltInToolNames(), "task_add"))
	request := AgentRequest{TaskShape: TaskShapeImmediateReply}

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, InstructionBundle{}, request, OutcomeContract{}, nil, nil)
	if filteredToolSet.IsAllowed("task_add") {
		t.Fatalf("expected immediate reply to hide unpinned tools, got %+v", filteredToolSet.ListToolNames())
	}

	request.PinnedToolNames = []string{"task_add"}
	filteredToolSet, _ = toolSetForAgentTurn(toolSet, InstructionBundle{}, request, OutcomeContract{}, nil, nil)
	if !filteredToolSet.IsAllowed("task_add") {
		t.Fatalf("expected the pinned tool to be exposed, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestReconstructedInstructionBundleExposesSelectedSkillTools(t *testing.T) {
	flowToolNames := []string{"task_add", "task_list", "task_update", "task_delete"}
	toolSet := testToolSet(append(testBuiltInToolNames(), flowToolNames...))
	request := AgentTurnRequest{
		ToolSet: toolSet,
		AvailableSkills: []SkillInstruction{{
			Name:           "internkim-flow",
			ToolReferences: flowToolNames,
		}},
		SkillDecisions: []SkillSelectionDecision{{Name: "internkim-flow", Status: "selected"}},
	}

	filteredToolSet, _ := toolSetForAgentTurn(toolSet, instructionBundleFromTurnRequest(request), AgentRequest{}, request.OutcomeContract, nil, nil)

	expectedToolNames := append(testBuiltInToolNames(), flowToolNames...)
	if !sameStringSet(filteredToolSet.ListToolNames(), expectedToolNames) {
		t.Fatalf("expected the reconstructed bundle to expose the selected skill tools, got %+v", filteredToolSet.ListToolNames())
	}
}

func sameStringSet(leftValues []string, rightValues []string) bool {
	if len(leftValues) != len(rightValues) {
		return false
	}
	rightValueByValue := map[string]bool{}
	for _, rightValue := range rightValues {
		rightValueByValue[rightValue] = true
	}
	for _, leftValue := range leftValues {
		if !rightValueByValue[leftValue] {
			return false
		}
	}
	return true
}
