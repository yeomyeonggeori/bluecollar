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
	tools, errorValue := agentActionTools(menu.offering(toolSet))
	if errorValue != nil {
		t.Fatalf("expected agent action tools: %v", errorValue)
	}
	return tools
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

func requestOffersTool(request model.ChatCompletionRequest, toolName string) bool {
	if len(request.Messages) > 0 && stringSliceContains(withdrawnToolNames(request.Messages[len(request.Messages)-1].Content), toolName) {
		return false
	}
	return hasActionTool(request.Tools, toolName) || strings.Contains(joinChatMessageContent(request.Messages), "\n- "+toolName+": ")
}

func listedInputSchema(t *testing.T, toolDefinitions []toolcontract.ToolDefinition, toolName string) map[string]any {
	t.Helper()
	marker := "- " + toolName + ": "
	for _, entry := range strings.Split(toolsCalledThroughCallText(toolDefinitions), "\n- ") {
		if !strings.HasPrefix("- "+entry, marker) {
			continue
		}
		_, schemaText, _ := strings.Cut(entry, "input schema: ")
		schema := map[string]any{}
		if errorValue := json.Unmarshal([]byte(strings.TrimSpace(schemaText)), &schema); errorValue != nil {
			t.Fatalf("listed schema of %s is not JSON: %v", toolName, errorValue)
		}
		return schema
	}
	t.Fatalf("expected %s among the tools called through call, got %s", toolName, toolsCalledThroughCallText(toolDefinitions))
	return nil
}

func withdrawnToolNames(stateText string) []string {
	marker, _, _ := strings.Cut(withdrawnToolsText([]string{"|"}), "|")
	_, names, isStated := strings.Cut(stateText, marker)
	if !isStated {
		return nil
	}
	names, _, _ = strings.Cut(names, ".")
	return strings.Split(names, ", ")
}
