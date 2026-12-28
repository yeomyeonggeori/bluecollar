package loop

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const writeRemoteWorkMemo = "재택근무 시범 운영 메모를 docx로 써 주세요."

type unfinishedFinishModel struct {
	finishCount int
}

func (languageModel *unfinishedFinishModel) GenerateResponse(context.Context, string) (string, error) {
	return "", nil
}

func (languageModel *unfinishedFinishModel) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	return model.StructuredResponse{Content: expectedChangesDocument(writeRemoteWorkMemo)}, nil
}

func (languageModel *unfinishedFinishModel) GenerateChatCompletion(_ context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if request.SchemaName != agentActionSchemaName {
		return model.ChatCompletionResponse{FinishReason: "stop", Message: model.ChatCompletionMessage{Role: "assistant", Content: remoteWorkMemoReply}}, nil
	}
	languageModel.finishCount++
	finish := nativeAgentActionToolCall("reply", `{"final":true,"message":"`+remoteWorkMemoReply+`","goalStatus":"in_progress","goalSatisfied":true,"attachments":[{"path":"`+remoteWorkMemoPath+`"}]}`)
	return model.ChatCompletionResponse{FinishReason: "tool_calls", Message: model.ChatCompletionMessage{Role: "assistant", ToolCalls: []model.ChatCompletionToolCall{finish}}}, nil
}

func TestAFinishRefusedAgainAndAgainOverOneFileEndsAndHandsTheFileOver(t *testing.T) {
	for name, expectation := range map[string]struct {
		carriedOut float64
		status     agentcontract.TaskStatus
	}{
		"the work is done":     {carriedOut: 0.97, status: agentcontract.TaskStatusCompleted},
		"the work is not done": {carriedOut: 0.1, status: agentcontract.TaskStatusBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			const iterationLimit = 100
			languageModel := &unfinishedFinishModel{}
			services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: iterationLimit, MaxToolCallCount: iterationLimit})
			services.runner.UseDecisionModel(&scriptedDecisionModel{noul: map[string]float64{"expected0": expectation.carriedOut}})
			toolSet := newTestToolSet([]string{toolcontract.FileDeliverToolName})
			deliveries := []string{}
			registerTestTool(toolSet, testToolDescriptor(toolcontract.FileDeliverToolName), deliverMemoVersions(&deliveries))

			result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"}, ConversationID: "conversation-1", Prompt: writeRemoteWorkMemo, ToolSet: toolSet})

			if errorValue != nil || result.TaskRun.Status != expectation.status {
				t.Fatalf("expected the turn to end %s, got %v %+v", expectation.status, errorValue, result.TaskRun)
			}
			if languageModel.finishCount >= iterationLimit || len(deliveries) != 1 {
				t.Fatalf("expected an unchanged file delivered once and the turn stopped before its limit, got %d deliveries over %d finishes", len(deliveries), languageModel.finishCount)
			}
			if len(result.Attachments) != 1 || result.Attachments[0].DevicePath != remoteWorkMemoPath {
				t.Fatalf("expected the file handed over at the stop, got %+v", result.Attachments)
			}
		})
	}
}
