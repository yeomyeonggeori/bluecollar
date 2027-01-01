package loop

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func selectedSkillInstructionList(instructionBundle InstructionBundle) []SkillInstruction {
	skillInstructionsByName := skillInstructionByName(instructionBundle.Skills)
	skillInstructions := []SkillInstruction{}
	for _, skillDecision := range instructionBundle.SkillDecisions {
		if skillDecision.Status != "selected" {
			continue
		}
		skillInstruction, isFound := skillInstructionsByName[skillDecision.Name]
		if !isFound {
			continue
		}
		skillInstructions = append(skillInstructions, skillInstruction)
	}
	return skillInstructions
}

func (agentKernel *AgentKernel) currentInstructionBundle() InstructionBundle {
	if agentKernel.instructionLoader != nil {
		return agentKernel.instructionLoader()
	}
	return InstructionBundle{
		Prompt:  agentKernel.instructionPrompt,
		Sources: append([]InstructionSource{}, agentKernel.instructionSources...),
	}
}

const judgedSkillReason = "decision_model"

func (agentKernel *AgentKernel) AvailableSkills() []SkillInstruction {
	return append([]SkillInstruction{}, agentKernel.currentInstructionBundle().Skills...)
}

func instructionBundleWithJudgedSkills(instructionBundle InstructionBundle, request AgentRequest, judgedSkillNames []string) InstructionBundle {
	profileName := normalizedAgentProfileName(request.ProfileName)
	defaultSkillInstructions := DefaultSkillInstructions()
	unreachableSkillDecisions := unreachableSkillDecisions(instructionBundle.Skills, request, profileName)
	isUnreachable := skillNamesDecided(unreachableSkillDecisions)
	readSkillInstructions := []SkillInstruction{}
	skillDecisions := []SkillSelectionDecision{}
	sources := append([]InstructionSource{}, instructionBundle.Sources...)
	for _, skillInstruction := range skillInstructionsNamed(instructionBundle.Skills, judgedSkillNames) {
		if isUnreachable[skillInstruction.Name] {
			continue
		}
		readSkillInstructions = append(readSkillInstructions, skillInstruction)
		skillDecisions = append(skillDecisions, selectedSkillDecision(skillInstruction, profileName, judgedSkillReason))
		sources = append(sources, skillInstruction.Source)
	}
	return InstructionBundle{
		Prompt: strings.TrimSpace(instructionBundle.Prompt),
		SkillPrompt: strings.Join(nonEmptyStrings([]string{
			instructionBundle.SkillPrompt,
			buildSelectedSkillInstructionPrompt(skillInstructionsWhoseToolsAreCallable(request.ToolSet, defaultSkillInstructions)),
			buildSelectedSkillInstructionPrompt(readSkillInstructions),
		}), "\n\n"),
		Sources:        sources,
		Skills:         appendSkillInstructions(instructionBundle.Skills, defaultSkillInstructions...),
		SkillDecisions: append(skillDecisions, unreachableSkillDecisions...),
	}
}

func unreachableSkillDecisions(skillInstructions []SkillInstruction, request AgentRequest, profileName string) []SkillSelectionDecision {
	decisions := []SkillSelectionDecision{}
	for _, skillInstruction := range skillInstructions {
		if !skillInstruction.IsReachableWith(request.ToolSet) {
			decisions = append(decisions, unreachableSkillDecision(skillInstruction, request, profileName))
		}
	}
	return decisions
}

func skillNamesDecided(decisions []SkillSelectionDecision) map[string]bool {
	names := map[string]bool{}
	for _, decision := range decisions {
		names[decision.Name] = true
	}
	return names
}

func skillInstructionsNamed(skillInstructions []SkillInstruction, skillNames []string) []SkillInstruction {
	instructionByName := skillInstructionByName(skillInstructions)
	named := []SkillInstruction{}
	for _, skillName := range skillNames {
		if skillInstruction, isFound := instructionByName[skillName]; isFound {
			named = append(named, skillInstruction)
		}
	}
	return named
}

func skillInstructionByName(skillInstructions []SkillInstruction) map[string]SkillInstruction {
	result := map[string]SkillInstruction{}
	for _, skillInstruction := range skillInstructions {
		result[skillInstruction.Name] = skillInstruction
	}
	return result
}

func instructionBundleWithPinnedSkills(instructionBundle InstructionBundle, request AgentRequest) InstructionBundle {
	pinnedSkillNames := stringSet(request.PinnedSkillNames)
	if len(pinnedSkillNames) == 0 {
		return instructionBundle
	}
	selectedSkillName := selectedSkillNames(instructionBundle.SkillDecisions)
	pinnedSkillInstructions := []SkillInstruction{}
	for _, skillInstruction := range instructionBundle.Skills {
		if !pinnedSkillNames[skillInstruction.Name] || selectedSkillName[skillInstruction.Name] {
			continue
		}
		pinnedSkillInstructions = append(pinnedSkillInstructions, skillInstruction)
		instructionBundle.SkillDecisions = append(instructionBundle.SkillDecisions, selectedSkillDecision(skillInstruction, normalizedAgentProfileName(request.ProfileName), "manual_require"))
		instructionBundle.Sources = append(instructionBundle.Sources, skillInstruction.Source)
	}
	if len(pinnedSkillInstructions) == 0 {
		return instructionBundle
	}
	instructionBundle.SkillPrompt = strings.Join(nonEmptyStrings([]string{
		instructionBundle.SkillPrompt,
		buildSelectedSkillInstructionPrompt(pinnedSkillInstructions),
	}), "\n\n")
	return instructionBundle
}

func instructionBundleWithToolOwningSkills(instructionBundle InstructionBundle, request AgentRequest, suggestedToolNames []string) InstructionBundle {
	if len(suggestedToolNames) == 0 {
		return instructionBundle
	}
	selectedSkillName := selectedSkillNames(instructionBundle.SkillDecisions)
	owningSkillInstructions := []SkillInstruction{}
	for _, skillInstruction := range instructionBundle.Skills {
		if selectedSkillName[skillInstruction.Name] {
			continue
		}
		owningToolName := firstOwnedSuggestedToolName(skillInstruction, suggestedToolNames)
		if owningToolName == "" {
			continue
		}
		owningSkillInstructions = append(owningSkillInstructions, skillInstruction)
		instructionBundle.SkillDecisions = append(instructionBundle.SkillDecisions, selectedSkillDecision(skillInstruction, normalizedAgentProfileName(request.ProfileName), "owns_suggested_tool "+owningToolName))
		instructionBundle.Sources = append(instructionBundle.Sources, skillInstruction.Source)
		selectedSkillName[skillInstruction.Name] = true
	}
	if len(owningSkillInstructions) == 0 {
		return instructionBundle
	}
	instructionBundle.SkillPrompt = strings.Join(nonEmptyStrings([]string{
		instructionBundle.SkillPrompt,
		buildSelectedSkillInstructionPrompt(owningSkillInstructions),
	}), "\n\n")
	return instructionBundle
}

func firstOwnedSuggestedToolName(skillInstruction SkillInstruction, suggestedToolNames []string) string {
	for _, toolName := range SkillToolNames(skillInstruction) {
		if stringSliceContains(suggestedToolNames, toolName) {
			return toolName
		}
	}
	return ""
}

func appendSkillInstructions(left []SkillInstruction, right ...SkillInstruction) []SkillInstruction {
	seenSkillNames := map[string]bool{}
	result := []SkillInstruction{}
	for _, skillInstruction := range left {
		if strings.TrimSpace(skillInstruction.Name) == "" || seenSkillNames[skillInstruction.Name] {
			continue
		}
		seenSkillNames[skillInstruction.Name] = true
		result = append(result, skillInstruction)
	}
	for _, skillInstruction := range right {
		if strings.TrimSpace(skillInstruction.Name) == "" || seenSkillNames[skillInstruction.Name] {
			continue
		}
		seenSkillNames[skillInstruction.Name] = true
		result = append(result, skillInstruction)
	}
	return result
}

func normalizedAgentProfileName(profileName string) string {
	trimmedProfileName := strings.TrimSpace(profileName)
	if trimmedProfileName == "" {
		return "default"
	}
	return trimmedProfileName
}

func skillInstructionsWhoseToolsAreCallable(toolSet *toolcontract.ToolSet, skillInstructions []SkillInstruction) []SkillInstruction {
	callable := []SkillInstruction{}
	for _, skillInstruction := range skillInstructions {
		if len(skillInstruction.ToolReferences) == 0 || anyToolIsRegistered(toolSet, skillInstruction.ToolReferences) {
			callable = append(callable, skillInstruction)
		}
	}
	return callable
}

func anyToolIsRegistered(toolSet *toolcontract.ToolSet, toolNames []string) bool {
	if toolSet == nil {
		return false
	}
	for _, toolName := range toolNames {
		if _, isRegistered := toolSet.ToolDefinition(strings.TrimSpace(toolName)); isRegistered {
			return true
		}
	}
	return false
}

func buildSelectedSkillInstructionPrompt(skillInstructions []SkillInstruction) string {
	skills := []string{}
	for _, skillInstruction := range skillInstructions {
		if strings.TrimSpace(skillInstruction.Prompt) != "" {
			skills = append(skills, selectedSkillInstructionPrompt(skillInstruction))
		}
	}
	if len(skills) == 0 {
		return ""
	}
	parts := []string{
		"Available skill references:",
		"These skills/tools are available if they fit the user's current goal. They are not mandatory. Do not change the requested output type to match a skill.",
		"Multiple skills may be selected at once, but only use the ones this specific request actually needs. Mentioning a topic (e.g. email, calendar, browsing) is not the same as being asked to act on it — ignore skills whose subject matter is not the actual task.",
	}
	return strings.Join(append(parts, skills...), "\n\n")
}

func selectedSkillInstructionPrompt(skillInstruction SkillInstruction) string {
	return strings.Join([]string{
		"Skill: " + strings.TrimSpace(skillInstruction.Name),
		"Source: " + selectedSkillSourcePath(skillInstruction),
		"Resolve relative scripts, references, and assets from the source directory.",
		strings.TrimSpace(skillInstruction.Prompt),
	}, "\n")
}

func selectedSkillSourcePath(skillInstruction SkillInstruction) string {
	sourcePath := strings.TrimSpace(strings.ReplaceAll(skillInstruction.Source.Path, "\\", "/"))
	if sourcePath == "" {
		return ""
	}
	if strings.HasSuffix(sourcePath, "/SKILL.md") {
		return sourcePath
	}
	return strings.TrimSuffix(sourcePath, "/") + "/SKILL.md"
}

func nonEmptyStrings(values []string) []string {
	result := []string{}
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			result = append(result, strings.TrimSpace(value))
		}
	}
	return result
}
