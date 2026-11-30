package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func actionToolsForState(t *testing.T, state agentTaskState) []model.ChatCompletionTool {
	t.Helper()
	return nativeAgentActionRequestFor(t, state).Tools
}

func actionToolsForDefinitions(t *testing.T, toolDefinitions []toolcontract.ToolDefinition, menu actionMenu) []model.ChatCompletionTool {
	t.Helper()
	menu.toolDefinitions = toolDefinitions
	tools, errorValue := agentActionTools(menu)
	if errorValue != nil {
		t.Fatalf("expected agent action tools: %v", errorValue)
	}
	return tools
}

func actionToolsForToolSet(t *testing.T, toolSet *toolcontract.ToolSet, menu actionMenu) []model.ChatCompletionTool {
	t.Helper()
	if toolSet != nil {
		menu.fileDeliverDefinition, _ = toolSet.ToolDefinition(toolcontract.FileDeliverToolName)
		return actionToolsForDefinitions(t, toolSet.ListToolDefinitions(), menu)
	}
	return actionToolsForDefinitions(t, nil, menu)
}

func actionToolsDocument(t *testing.T, tools []model.ChatCompletionTool) string {
	t.Helper()
	document, errorValue := json.Marshal(tools)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return string(document)
}

func actionToolParameters(t *testing.T, tools []model.ChatCompletionTool, toolName string) map[string]any {
	t.Helper()
	for _, tool := range tools {
		if tool.Function.Name != toolName {
			continue
		}
		var parameters map[string]any
		if errorValue := json.Unmarshal(tool.Function.Parameters, &parameters); errorValue != nil {
			t.Fatalf("tool %q parameters are not JSON: %v", toolName, errorValue)
		}
		return parameters
	}
	t.Fatalf("expected a tool named %q among %s", toolName, actionToolsDocument(t, tools))
	return nil
}

func hasActionTool(tools []model.ChatCompletionTool, toolName string) bool {
	for _, tool := range tools {
		if tool.Function.Name == toolName {
			return true
		}
	}
	return false
}

func joinChatMessageContent(messages []model.ChatCompletionMessage) string {
	contents := make([]string, 0, len(messages))
	for _, message := range messages {
		contents = append(contents, message.Content)
	}
	return strings.Join(contents, "\n")
}

func answerAgentActionFromScript(ctx context.Context, script looptest.StructuredScript, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, script, request)
}

var (
	oneResponse  = looptest.OneResponse
	progressNote = looptest.ProgressNote
)

func (languageModel intakeDecisionLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel deadlineBlockingRouterLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *routerThenBlockingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *deadlineCapturingFinishLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *stubStructuredLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel failingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *blockingFailureWordingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel labeledLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel deadlineBlockingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *recoveryChatNoticeProvider) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *truncatingSummaryLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel staticStructuredLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *contractArbitrationSequenceLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *schemaStructuredLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *contextSummaryLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *sequenceLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel *structuredFailureTextRecoveryLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel failingRecoveryLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}

func (languageModel localRecoveryFallbackLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return answerAgentActionFromScript(ctx, languageModel, request)
}
