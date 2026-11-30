package acpagent

import (
	"context"

	"github.com/yeomyeonggeori/bluecollar/loop/looptest"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func (languageModel *scriptedLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel questioningLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *routingStateLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel wireRecordingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *panickingLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *routingProbeLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *expectedChangesProbeLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *requesterContextLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}

func (languageModel *everyCallRequesterLanguageModel) GenerateChatCompletion(ctx context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	return looptest.AnswerActionChat(ctx, languageModel, request)
}
