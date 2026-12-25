package loop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const reasoningSlotName = "reasoning"

type actionMenu struct {
	canReply              bool
	canFail               bool
	canDelegate           bool
	canAttachFiles        bool
	hasFailureDebt        bool
	fileDeliverDefinition toolcontract.ToolDefinition
	kernelToolDefinitions []toolcontract.ToolDefinition
	toolDefinitions       []toolcontract.ToolDefinition
	canCallTools          bool
}

type controlAction struct {
	name        string
	description string
	schema      map[string]any
}

const fileCarryingReplyDescription = "Send the requester your message and the files listed in attachments. Text you write without this call is taken as a final reply with no files."

func ActionToolsForToolSet(toolSet *toolcontract.ToolSet) ([]model.ChatCompletionTool, error) {
	menu := actionMenu{canReply: true, canAttachFiles: isToolCallable(toolSet, toolcontract.FileDeliverToolName)}
	return agentActionTools(menu.offering(toolSet))
}

func (menu actionMenu) offering(toolSet *toolcontract.ToolSet) actionMenu {
	if toolSet == nil {
		return menu
	}
	menu.fileDeliverDefinition, _ = toolSet.ToolDefinition(toolcontract.FileDeliverToolName)
	menu.kernelToolDefinitions = callableDefinitionsWhere(toolSet, func(toolName string) bool { return !isCalledThroughCall(toolSet, toolName) })
	menu.toolDefinitions = callableDefinitionsWhere(toolSet, func(toolName string) bool { return isCalledThroughCall(toolSet, toolName) })
	menu.canCallTools = true
	return menu
}

func callableDefinitionsWhere(toolSet *toolcontract.ToolSet, belongs func(toolName string) bool) []toolcontract.ToolDefinition {
	definitions := []toolcontract.ToolDefinition{}
	for _, definition := range toolSet.ListToolDefinitions() {
		if _, isCallable := toolInputSchema(definition); isCallable && belongs(definition.Name) {
			definitions = append(definitions, definition)
		}
	}
	sort.Slice(definitions, func(first int, second int) bool { return definitions[first].Name < definitions[second].Name })
	return definitions
}

func isCalledThroughCall(toolSet *toolcontract.ToolSet, toolName string) bool {
	return toolSet != nil && !toolSet.IsBuiltInTool(toolName)
}

func isControlActionName(name string) bool {
	switch strings.TrimSpace(name) {
	case "reply", "fail", "delegate":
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
	kernelTools, errorValue := toolDefinitionTools(menu.kernelToolDefinitions)
	if errorValue != nil {
		return nil, errorValue
	}
	tools = append(tools, kernelTools...)
	if menu.canCallTools {
		tool, errorValue := callTool()
		if errorValue != nil {
			return nil, errorValue
		}
		tools = append(tools, tool)
	}
	if len(tools) == 0 {
		return agentActionToolsOfferingOnlyFail()
	}
	return tools, rejectDuplicateToolNames(tools)
}

func offeredControlActions(menu actionMenu) []controlAction {
	actions := []controlAction{}
	if menu.canReply {
		replySchema := replyActionSchemaWithOptions(menu.hasFailureDebt, menu.fileDeliverDefinition, menu.canAttachFiles)
		actions = append(actions, controlAction{name: "reply", description: replyDescription(menu.canAttachFiles), schema: replySchema})
	}
	if menu.canFail {
		actions = append(actions, controlAction{name: "fail", schema: failActionSchema()})
	}
	if menu.canDelegate {
		actions = append(actions, controlAction{name: "delegate", schema: delegateActionSchema()})
	}
	return actions
}

func replyDescription(canAttachFiles bool) string {
	if !canAttachFiles {
		return ""
	}
	return fileCarryingReplyDescription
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
	return functionTool(action.name, action.description, parameters), nil
}

func controlActionParameters(action controlAction) map[string]any {
	properties := map[string]any{}
	for name, schema := range action.schema["properties"].(map[string]any) {
		properties[name] = schema
	}
	delete(properties, "action")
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

func callTool() (model.ChatCompletionTool, error) {
	parameters, errorValue := json.Marshal(model.CallToolParameters())
	if errorValue != nil {
		return model.ChatCompletionTool{}, errorValue
	}
	parameters, errorValue = parametersWithReasoningSlot(parameters)
	if errorValue != nil {
		return model.ChatCompletionTool{}, errorValue
	}
	return model.CallTool(parameters), nil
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

func toolsCalledThroughCallText(toolDefinitions []toolcontract.ToolDefinition) string {
	tools := []model.ToolCalledThroughCall{}
	for _, toolDefinition := range toolDefinitions {
		inputSchema, isCallable := toolInputSchema(toolDefinition)
		if !isCallable {
			continue
		}
		schemaDocument, errorValue := readableJSON(inputSchema)
		if errorValue != nil {
			continue
		}
		tools = append(tools, model.ToolCalledThroughCall{Name: toolDefinition.Name, Description: toolDefinition.ModelFacingDescription(), InputSchema: schemaDocument})
	}
	return model.ToolsCalledThroughCallText(tools)
}

func ToolsCalledThroughCallForToolSet(toolSet *toolcontract.ToolSet) string {
	return toolsCalledThroughCallText(actionMenu{}.offering(toolSet).toolDefinitions)
}

func readableJSON(value any) (string, error) {
	var document bytes.Buffer
	encoder := json.NewEncoder(&document)
	encoder.SetEscapeHTML(false)
	if errorValue := encoder.Encode(value); errorValue != nil {
		return "", errorValue
	}
	return strings.TrimSpace(document.String()), nil
}

func calledToolAction(callArguments map[string]json.RawMessage, reasoning string) (turnActionDocument, error) {
	toolName, toolInput, isReadable := model.CalledTool(callArguments)
	if !isReadable {
		return turnActionDocument{}, unreadableModelActionError{reason: "call must name a listed tool in tool and give its input as a JSON object written to that tool's input schema"}
	}
	return turnActionDocument{Action: "continue", ToolName: toolName, ToolInput: toolInput, AssistantText: strings.TrimSpace(reasoning)}, nil
}

type nativeMenu struct {
	tools           []model.ChatCompletionTool
	listedToolNames []string
}

func (menu nativeMenu) offers(toolName string) bool {
	return containsNativeAgentTool(menu.tools, toolName) || stringSliceContains(menu.listedToolNames, toolName)
}

func (menu nativeMenu) toolThatCalls(toolName string) string {
	if containsNativeAgentTool(menu.tools, toolName) {
		return toolName
	}
	if stringSliceContains(menu.listedToolNames, toolName) {
		return model.CallToolName
	}
	return ""
}

func toolDefinitionNames(toolDefinitions []toolcontract.ToolDefinition) []string {
	toolNames := make([]string, 0, len(toolDefinitions))
	for _, toolDefinition := range toolDefinitions {
		toolNames = append(toolNames, toolDefinition.Name)
	}
	return toolNames
}
