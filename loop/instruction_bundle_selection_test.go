package loop

import (
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestInstructionBundleWithToolOwningSkillsSelectsMissedOwner(t *testing.T) {
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{Name: "web-search", ToolReferences: []string{"web_search"}},
			{Name: "direct-message", ToolReferences: []string{"message_send", "message_send"}},
		},
		SkillDecisions: []SkillSelectionDecision{{Name: "web-search", Status: "selected", Reason: "embedding_similarity"}},
	}

	amendedBundle := instructionBundleWithToolOwningSkills(instructionBundle, AgentRequest{}, []string{"message_send", "edit"})

	if !selectedSkillNames(amendedBundle.SkillDecisions)["direct-message"] {
		t.Fatalf("expected the skill owning a suggested tool to be selected, got %+v", amendedBundle.SkillDecisions)
	}
	unchangedBundle := instructionBundleWithToolOwningSkills(instructionBundle, AgentRequest{}, []string{"web_search"})
	if selectedSkillNames(unchangedBundle.SkillDecisions)["direct-message"] {
		t.Fatalf("expected no owner selection without a suggested tool match, got %+v", unchangedBundle.SkillDecisions)
	}
}

func TestSkillsWithNothingToSayCarryNoGuidance(t *testing.T) {
	prompt := buildSelectedSkillInstructionPrompt([]SkillInstruction{{Name: "presentation"}, {Name: "paperwork"}})

	if prompt != "" {
		t.Fatalf("three paragraphs about how to use skills, and no skills: %q", prompt)
	}
}

func TestASkillWithSomethingToSayCarriesTheGuidance(t *testing.T) {
	prompt := buildSelectedSkillInstructionPrompt([]SkillInstruction{{Name: "presentation"}, {Name: "paperwork", Prompt: "fill the form"}})

	if !strings.Contains(prompt, "Available skill references:") || !strings.Contains(prompt, "fill the form") {
		t.Fatalf("the skill that has something to say still brings its guidance: %q", prompt)
	}
	if strings.Contains(prompt, "Skill: presentation") {
		t.Fatalf("a skill with an empty prompt has nothing to contribute: %q", prompt)
	}
}

func TestASkillBodyRidesOnlyWithItsTools(t *testing.T) {
	shellOnly := toolcontract.NewToolSet([]string{toolcontract.BashToolName})
	memorySkill := SkillInstruction{Name: "memory", Prompt: "Call memory_search before answering.", ToolReferences: []string{"memory_search", "memory_remember"}}
	workflowSkill := SkillInstruction{Name: "handbook", Prompt: "Follow the escalation order."}

	kept := skillInstructionsWhoseToolsAreCallable(shellOnly, []SkillInstruction{memorySkill, workflowSkill})

	if len(kept) != 1 || kept[0].Name != "handbook" {
		t.Fatalf("a body ordering calls to tools the palette does not hold rides on every request as weight the model cannot act on: %+v", kept)
	}
}
