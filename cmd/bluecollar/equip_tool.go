package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/decisionconfig"
	"github.com/yeomyeonggeori/bluecollar/intake"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var equipInputSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "need": {"type": "string"}
  },
  "required": ["need"]
}`)

var equipOutputSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "selectedTools": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "name": {"type": "string"},
          "description": {"type": "string"}
        },
        "required": ["name", "description"]
      }
    },
    "selectedSkills": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "properties": {
          "name": {"type": "string"},
          "description": {"type": "string"}
        },
        "required": ["name", "description"]
      }
    }
  },
  "required": ["selectedTools", "selectedSkills"]
}`)

type equipInput struct {
	Need string `json:"need"`
}

func configuredToolSelector(diagnosticOutput io.Writer) agentcontract.ToolSelector {
	decisionModel := decisionconfig.ConfiguredDecisionModel(diagnosticOutput)
	if decisionModel == nil {
		return nil
	}
	return intake.NewDecisionPlanner(decisionModel, nil)
}

func registerEquipTool(toolSet *toolcontract.ToolSet, toolSelector agentcontract.ToolSelector) {
	toolcontract.RegisterToolFunction(toolSet, toolcontract.ToolFunction[equipInput, toolcontract.ToolResult]{
		Definition: toolcontract.ToolDefinition{
			ID:              "bluecollar/equip",
			ProviderID:      toolcontract.BuiltInToolProviderID,
			Name:            toolcontract.EquipToolName,
			Description:     "Describe in one sentence what you need a tool to do, and get back the tools that do it with a one-line description each. They become callable on your next step.",
			WhenToUse:       "the tool you need is not in hand.",
			WhenNotToUse:    "a tool in this step already does the job.",
			Visibility:      toolcontract.ToolVisibilityModel,
			InputSchema:     equipInputSchema,
			OutputSchema:    equipOutputSchema,
			ResultContract:  &toolcontract.ToolResultContract{Schema: equipOutputSchema},
			SideEffectClass: toolcontract.ToolSideEffectRead,
		},
		Handler: func(toolContext context.Context, input equipInput) (toolcontract.ToolResult, error) {
			return equip(toolContext, input, toolSelector, toolSet)
		},
		Result: toolcontract.IdentityToolResult,
	})
}

func equip(toolContext context.Context, input equipInput, toolSelector agentcontract.ToolSelector, availableToolSet *toolcontract.ToolSet) (toolcontract.ToolResult, error) {
	if strings.TrimSpace(input.Need) == "" {
		return toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, toolcontract.EquipToolName, "need must say what the tool has to do"), nil
	}
	equipped, errorValue := toolSelector.Equip(toolContext, agentcontract.ToolSelectionNeed{Need: input.Need, ToolSet: availableToolSet})
	if errorValue != nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureDependencyUnavailable, toolcontract.FailureCodes.Unavailable, toolcontract.EquipToolName, "tool selection failed: "+errorValue.Error()), nil
	}
	document, marshalError := json.Marshal(equipped)
	if marshalError != nil {
		return toolcontract.ToolFailureResult(toolcontract.FailureUnknown, toolcontract.FailureCodes.OperationFailed, toolcontract.EquipToolName, marshalError.Error()), nil
	}
	return toolcontract.ToolSuccessData(equippedToolsSummary(equipped.SelectedTools), document), nil
}

func equippedToolsSummary(selectedTools []agentcontract.SelectedTool) string {
	if len(selectedTools) == 0 {
		return "No tool in the catalog matches that need."
	}
	lines := make([]string, 0, len(selectedTools)+1)
	lines = append(lines, "Callable from your next step:")
	for _, selectedTool := range selectedTools {
		lines = append(lines, "- "+selectedTool.Name+describedToolSuffix(selectedTool.Description))
	}
	return strings.Join(lines, "\n")
}

func describedToolSuffix(description string) string {
	if strings.TrimSpace(description) == "" {
		return ""
	}
	return " — " + strings.TrimSpace(description)
}
