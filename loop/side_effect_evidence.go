package loop

import (
	"path/filepath"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func isOneShotCompletionEvidenceTool(toolSet *toolcontract.ToolSet, toolName string) bool {
	toolDefinition, isFound := toolDefinitionForName(toolSet, toolName)
	if !isFound || toolDefinition.Completion.Mode != toolcontract.ToolCompletionObservation {
		return false
	}
	return ToolDefinitionRequiresSideEffectEvidence(toolDefinition)
}

func relativeWorkspacePath(workspaceRootPath string, path string) string {
	relativePath, errorValue := filepath.Rel(workspaceRootPath, path)
	if errorValue != nil || strings.HasPrefix(relativePath, "..") {
		return filepath.Base(path)
	}
	return relativePath
}

func evidenceToolIsReadOnly(toolSet *toolcontract.ToolSet, toolName string) bool {
	if toolSet == nil {
		return false
	}
	definition, isFound := toolSet.ToolDefinition(toolName)
	if !isFound {
		return false
	}
	switch toolcontract.ToolDefinitionSideEffectClass(definition) {
	case toolcontract.ToolSideEffectRead, toolcontract.ToolSideEffectComputation:
		return true
	default:
		return false
	}
}

func requiredEvidenceToolNeedsSuccessfulSideEffect(toolSet *toolcontract.ToolSet, toolName string) bool {
	if toolSet == nil {
		return false
	}
	toolDefinition, isFound := toolSet.ToolDefinition(toolName)
	return isFound && ToolDefinitionRequiresSideEffectEvidence(toolDefinition)
}
