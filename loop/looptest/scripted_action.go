package looptest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type StructuredScript interface {
	GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error)
}

func AnswerActionChat(ctx context.Context, script StructuredScript, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if request.SchemaName != llmcalls.AgentActionSchemaName {
		return model.ChatCompletionResponse{}, fmt.Errorf("a scripted model answers agent actions only, not %q", request.SchemaName)
	}
	response, errorValue := script.GenerateStructuredResponse(ctx, structuredRequestFor(request))
	if errorValue != nil {
		return model.ChatCompletionResponse{}, errorValue
	}
	return chatResponseFor(response), nil
}

func OneResponse(actionDocuments ...string) string {
	return "[" + strings.Join(actionDocuments, ",") + "]"
}

func ProgressNote(message string) string {
	document, _ := json.Marshal(map[string]any{"action": "reply", "final": false, "message": message})
	return string(document)
}

func structuredRequestFor(request model.ChatCompletionRequest) model.StructuredResponseRequest {
	messages := make([]model.Message, 0, len(request.Messages))
	for _, message := range request.Messages {
		messages = append(messages, model.Message{Role: message.Role, Content: message.Content, Parts: message.Parts})
	}
	toolsDocument, _ := json.Marshal(request.Tools)
	return model.StructuredResponseRequest{
		Messages:               messages,
		StructuredOutputSchema: model.StructuredOutputSchema{Name: request.SchemaName, Document: string(toolsDocument)},
		GenerationOptions:      request.GenerationOptions,
	}
}

func chatResponseFor(response model.StructuredResponse) model.ChatCompletionResponse {
	return model.ChatCompletionResponse{
		FinishReason:     "tool_calls",
		ProviderName:     response.ProviderName,
		UpstreamProvider: response.UpstreamProvider,
		ModelName:        response.ModelName,
		ModelTier:        response.ModelTier,
		SelectedBackend:  response.SelectedBackend,
		Usage:            response.Usage,
		UsedFallback:     response.UsedFallback,
		FallbackReason:   response.FallbackReason,
		Message:          model.ChatCompletionMessage{Role: "assistant", ToolCalls: toolCallsFor(response.Content)},
	}
}

func toolCallsFor(content string) []model.ChatCompletionToolCall {
	var documents []json.RawMessage
	if json.Unmarshal([]byte(content), &documents) != nil {
		documents = []json.RawMessage{json.RawMessage(content)}
	}
	toolCalls := make([]model.ChatCompletionToolCall, 0, len(documents))
	for index, document := range documents {
		toolName, arguments := toolCallFor(document)
		toolCalls = append(toolCalls, model.ChatCompletionToolCall{
			ID:       fmt.Sprintf("scripted-action-%d", index+1),
			Type:     "function",
			Function: model.ChatCompletionToolCallFunction{Name: toolName, Arguments: arguments},
		})
	}
	return toolCalls
}

func toolCallFor(actionDocument json.RawMessage) (string, string) {
	var document map[string]json.RawMessage
	if json.Unmarshal(actionDocument, &document) != nil || document == nil {
		return "reply", string(actionDocument)
	}
	var action string
	_ = json.Unmarshal(document["action"], &action)
	if action != "continue" {
		delete(document, "action")
		arguments, _ := json.Marshal(document)
		return action, string(arguments)
	}
	var toolName string
	_ = json.Unmarshal(document["toolName"], &toolName)
	return toolName, toolInputArguments(document["toolInput"])
}

func toolInputArguments(toolInput json.RawMessage) string {
	if len(toolInput) == 0 || string(toolInput) == "null" {
		return "{}"
	}
	return string(toolInput)
}
