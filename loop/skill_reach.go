package loop

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func unreachableSkillDecision(skillInstruction SkillInstruction, request AgentRequest, profileName string) SkillSelectionDecision {
	return SkillSelectionDecision{
		Name:                  skillInstruction.Name,
		Status:                "skipped",
		Reason:                "missing_tool_references",
		ProfileName:           profileName,
		MissingToolReferences: missingToolReferences(skillInstruction, request),
		Source:                skillInstruction.Source,
	}
}

func missingToolReferences(skillInstruction SkillInstruction, request AgentRequest) []string {
	missingToolReferences := []string{}
	for _, toolName := range SkillToolNames(skillInstruction) {
		if !requestHasToolName(request, toolName) {
			missingToolReferences = append(missingToolReferences, strings.TrimSpace(toolName))
		}
	}
	return missingToolReferences
}

func SkillToolNames(skillInstruction SkillInstruction) []string {
	return appendUniqueStrings(skillInstruction.ToolReferences)
}

func requestHasToolName(request AgentRequest, toolName string) bool {
	if request.ToolSet == nil {
		return false
	}
	return requestToolSetCanReachTool(request.ToolSet, toolName)
}

func requestToolSetCanReachTool(toolSet *toolcontract.ToolSet, toolName string) bool {
	return toolSet.IsAllowed(toolName) || toolSet.CanExpose(toolName)
}

func unreadSkillDecision(skillInstruction SkillInstruction, profileName string) SkillSelectionDecision {
	return SkillSelectionDecision{
		Name:        skillInstruction.Name,
		Status:      "skipped",
		Reason:      "over_text_limit",
		ProfileName: profileName,
		Source:      skillInstruction.Source,
	}
}

func selectedSkillDecision(skillInstruction SkillInstruction, profileName string, reason string) SkillSelectionDecision {
	return SkillSelectionDecision{
		Name:        skillInstruction.Name,
		Status:      "selected",
		Reason:      reason,
		ProfileName: profileName,
		Source:      skillInstruction.Source,
	}
}
