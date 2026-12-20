package loop

import "github.com/yeomyeonggeori/blueprotocol/toolcontract"

func isKernelToolName(toolName string) bool {
	switch toolName {
	case toolcontract.BashToolName, toolcontract.ReadToolName, toolcontract.AskInputToolName, toolcontract.AskConfirmToolName,
		toolcontract.FileDeliverToolName, toolcontract.AskChoiceToolName, toolcontract.SkillSearchToolName, toolcontract.FileReadToolName,
		toolcontract.WriteToolName, toolcontract.FileDeleteToolName, toolcontract.EditToolName, toolcontract.FilePreviewToolName,
		toolcontract.ImageReadToolName, toolcontract.ConversationHistoryToolName, toolcontract.PlanToolName, toolcontract.EquipToolName:
		return true
	default:
		return false
	}
}
