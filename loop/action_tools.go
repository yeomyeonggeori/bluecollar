package loop

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const reasoningSlotName = "reasoning"

type actionMenu struct {
	canReply              bool
	canFail               bool
	canSetQualityCriteria bool
	canDelegate           bool
	canAttachFiles        bool
	hasFailureDebt        bool
	fileDeliverDefinition toolcontract.ToolDefinition
	toolDefinitions       []toolcontract.ToolDefinition
}

type controlAction struct {
	name             string
	schema           map[string]any
	omittedArguments []string
}

func ActionToolsForToolSet(toolSet *toolcontract.ToolSet) ([]model.ChatCompletionTool, error) {
	menu := actionMenu{canReply: true, canAttachFiles: isToolCallable(toolSet, toolcontract.FileDeliverToolName)}
	return agentActionTools(menu.offering(toolSet))
}

func (menu actionMenu) offering(toolSet *toolcontract.ToolSet) actionMenu {
	if toolSet == nil {
		return menu
	}
	menu.fileDeliverDefinition, _ = toolSet.ToolDefinition(toolcontract.FileDeliverToolName)
	menu.toolDefinitions = toolSet.ListToolDefinitions()
	return menu
}

func isControlActionName(name string) bool {
	switch strings.TrimSpace(name) {
	case "reply", "fail", "set_quality_criteria", "delegate":
		return true
	default:
		return false
	}
}

func agentActionTools(menu actionMenu) ([]model.ChatCompletionTool, error) {
	tools := []model.ChatCompletionTool{}
	for _, action := range offeredControlActions(menu) {
		tool, errorValue := controlActionTool(action)
		if errorValue != nil {
			return nil, errorValue
		}
		tools = append(tools, tool)
	}
	toolTools, errorValue := toolDefinitionTools(menu.toolDefinitions)
	if errorValue != nil {
		return nil, errorValue
	}
	tools = append(tools, toolTools...)
	if len(tools) == 0 {
		return agentActionToolsOfferingOnlyFail()
	}
	return tools, rejectDuplicateToolNames(tools)
}

func offeredControlActions(menu actionMenu) []controlAction {
	actions := []controlAction{}
	if menu.canReply {
		replySchema := replyActionSchemaWithOptions(menu.hasFailureDebt, menu.fileDeliverDefinition, menu.canAttachFiles)
		actions = append(actions, controlAction{name: "reply", schema: replySchema, omittedArguments: []string{"completionEvidenceIDs"}})
	}
	if menu.canFail {
		actions = append(actions, controlAction{name: "fail", schema: failActionSchema()})
	}
	if menu.canSetQualityCriteria {
		actions = append(actions, controlAction{name: "set_quality_criteria", schema: setQualityCriteriaActionSchema()})
	}
	if menu.canDelegate {
		actions = append(actions, controlAction{name: "delegate", schema: delegateActionSchema()})
	}
	return actions
}

func agentActionToolsOfferingOnlyFail() ([]model.ChatCompletionTool, error) {
	tool, errorValue := controlActionTool(controlAction{name: "fail", schema: failActionSchema()})
	if errorValue != nil {
		return nil, errorValue
	}
	return []model.ChatCompletionTool{tool}, nil
}

func controlActionTool(action controlAction) (model.ChatCompletionTool, error) {
	parameters, errorValue := json.Marshal(controlActionParameters(action))
	if errorValue != nil {
		return model.ChatCompletionTool{}, errorValue
	}
	parameters, errorValue = parametersWithReasoningSlot(parameters)
	if errorValue != nil {
		return model.ChatCompletionTool{}, errorValue
	}
	return functionTool(action.name, "", parameters), nil
}

func controlActionParameters(action controlAction) map[string]any {
	properties := map[string]any{}
	for name, schema := range action.schema["properties"].(map[string]any) {
		properties[name] = schema
	}
	delete(properties, "action")
	for _, name := range action.omittedArguments {
		delete(properties, name)
	}
	parameters := map[string]any{}
	for key, value := range action.schema {
		parameters[key] = value
	}
	parameters["properties"] = properties
	parameters["required"] = sortedPropertyNames(properties)
	return parameters
}

func toolDefinitionTools(toolDefinitions []toolcontract.ToolDefinition) ([]model.ChatCompletionTool, error) {
	tools := []model.ChatCompletionTool{}
	for _, toolDefinition := range toolDefinitions {
		inputSchema, isCallable := toolInputSchema(toolDefinition)
		if !isCallable {
			continue
		}
		if strings.TrimSpace(toolDefinition.Name) == "" {
			return nil, errors.New("a tool offered to the model as an action has no name")
		}
		parameters, errorValue := json.Marshal(inputSchema)
		if errorValue != nil {
			return nil, errorValue
		}
		parameters, errorValue = parametersWithReasoningSlot(parameters)
		if errorValue != nil {
			return nil, errorValue
		}
		tools = append(tools, functionTool(toolDefinition.Name, toolDefinition.ModelFacingDescription(), parameters))
	}
	return tools, nil
}

func functionTool(name string, description string, parameters json.RawMessage) model.ChatCompletionTool {
	return model.ChatCompletionTool{Type: "function", Function: model.ChatCompletionFunction{
		Name: name, Description: description, Parameters: parameters,
	}}
}

func rejectDuplicateToolNames(tools []model.ChatCompletionTool) error {
	toolNames := map[string]bool{}
	for _, tool := range tools {
		if toolNames[tool.Function.Name] {
			return fmt.Errorf("native agent action tool %q is duplicated", tool.Function.Name)
		}
		toolNames[tool.Function.Name] = true
	}
	return nil
}

func parametersWithReasoningSlot(parameters json.RawMessage) (json.RawMessage, error) {
	var document map[string]json.RawMessage
	if errorValue := json.Unmarshal(parameters, &document); errorValue != nil {
		return nil, errorValue
	}
	propertiesDocument, errorValue := propertiesEndingWithReasoningSlot(document["properties"])
	if errorValue != nil {
		return nil, errorValue
	}
	document["properties"] = propertiesDocument
	var requiredFields []string
	_ = json.Unmarshal(document["required"], &requiredFields)
	document["required"], _ = json.Marshal(append(requiredFields, reasoningSlotName))
	return json.Marshal(document)
}

func propertiesEndingWithReasoningSlot(propertiesDocument json.RawMessage) (json.RawMessage, error) {
	var toolProperties map[string]json.RawMessage
	if json.Unmarshal(propertiesDocument, &toolProperties) != nil || toolProperties == nil {
		toolProperties = map[string]json.RawMessage{}
	}
	delete(toolProperties, reasoningSlotName)
	toolPropertiesDocument, errorValue := json.Marshal(toolProperties)
	if errorValue != nil {
		return nil, errorValue
	}
	reasoningSlot, _ := json.Marshal(map[string]string{
		"type":        "string",
		"description": "Think here before acting: what the last results showed and why this call is next. Carried into your next step. One or two sentences.",
	})
	reasoningEntry := `"` + reasoningSlotName + `":` + string(reasoningSlot)
	if len(toolProperties) > 0 {
		reasoningEntry = "," + reasoningEntry
	}
	return json.RawMessage(strings.TrimSuffix(string(toolPropertiesDocument), "}") + reasoningEntry + "}"), nil
}
