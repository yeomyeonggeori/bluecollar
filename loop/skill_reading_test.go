package loop

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

type skillShelf struct {
	textByName map[string]string
	readNames  []string
}

func (shelf *skillShelf) skills(names ...string) []SkillInstruction {
	skills := []SkillInstruction{}
	for _, name := range names {
		skills = append(skills, SkillInstruction{Name: name, Description: "about " + name, ReadPrompt: func(context.Context) (string, error) {
			shelf.readNames = append(shelf.readNames, name)
			text, isHeld := shelf.textByName[name]
			if !isHeld {
				return "", errors.New("the host has no text for " + name)
			}
			return text, nil
		}})
	}
	return skills
}

func TestOnlyTheTextOfAJudgedSkillIsReadFromTheHost(t *testing.T) {
	shelf := &skillShelf{textByName: map[string]string{"office": "BODY OF office", "mail": "BODY OF mail"}}
	request := AgentRequest{ToolSet: testToolSet([]string{"bash"})}

	bundle := instructionBundleWithJudgedSkills(t.Context(), InstructionBundle{Skills: shelf.skills("office", "mail", "crm")}, request, []string{"office"})

	if !slices.Equal(shelf.readNames, []string{"office"}) || !strings.Contains(bundle.SkillPrompt, "BODY OF office") {
		t.Fatalf("expected the judged skill's text and no other to be read, got %v", shelf.readNames)
	}
}

func TestReadingStopsWhereTheTextLimitDoes(t *testing.T) {
	shelf := &skillShelf{textByName: map[string]string{"first": strings.Repeat("x", 6), "second": strings.Repeat("x", 6), "third": "x"}}

	reading := readSkillsWithin(t.Context(), 10, shelf.skills("first", "second", "third"))

	if len(reading.written) != 1 || len(reading.unwritten) != 2 || !slices.Equal(shelf.readNames, []string{"first", "second"}) {
		t.Fatalf("expected nothing read once the text is full, read %v", shelf.readNames)
	}
}

func TestASkillWhoseTextCannotBeReadIsNamedToTheModelAndOnTheRecord(t *testing.T) {
	shelf := &skillShelf{textByName: map[string]string{"office": "BODY OF office"}}
	request := AgentRequest{ToolSet: testToolSet([]string{"bash"}), PinnedSkillNames: []string{"crm"}}

	bundle := instructionBundleWithJudgedSkills(t.Context(), InstructionBundle{Skills: shelf.skills("office", "mail", "crm")}, request, []string{"mail", "office"})
	bundle = instructionBundleWithPinnedSkills(t.Context(), bundle, request)

	if names := selectedSkillNameList(bundle.SkillDecisions); !slices.Equal(names, []string{"office"}) {
		t.Fatalf("expected only the skill that was read to count as read, got %v", names)
	}
	for _, name := range []string{"mail", "crm"} {
		if !strings.Contains(bundle.SkillPrompt, "- "+name+": about "+name) {
			t.Fatalf("expected %s to be named so the model can go and read it, got %q", name, bundle.SkillPrompt)
		}
		if !slices.ContainsFunc(bundle.SkillDecisions, func(decision SkillSelectionDecision) bool {
			return decision.Name == name && strings.HasPrefix(decision.Reason, textUnavailableReason) && strings.Contains(decision.Reason, "no text for "+name)
		}) {
			t.Fatalf("expected why %s was not read on the record, got %+v", name, bundle.SkillDecisions)
		}
	}
}
