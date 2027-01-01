package toolexposure

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func ToolNamesMatch(leftToolName string, rightToolName string) bool {
	return strings.TrimSpace(leftToolName) == strings.TrimSpace(rightToolName)
}

func IsArtifactDeliveryTool(toolName string) bool {
	return strings.TrimSpace(toolName) == toolcontract.FileDeliverToolName
}
