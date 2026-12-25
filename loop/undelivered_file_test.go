package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const askForTheWorkbook = "거래처 목록을 엑셀로 만들어줘"

func workbookMade() []turnObservation {
	return fileMadeByCommandThenDelivered("python3 make_list.py ~/documents/clients.xlsx", "clients.xlsx", "application/vnd.ms-excel")
}

func unmetWorkbookCheck(t *testing.T, observations []turnObservation, gap string) (changeCheck, *scriptedDecisionModel) {
	t.Helper()
	decisionModel := &scriptedDecisionModel{noul: map[string]float64{"expected0": 0.1}, choice: map[string]string{"gap0": gap}}
	request := AgentTurnRequest{Prompt: askForTheWorkbook, ToolSet: kernelFileToolSet()}
	check, errorValue := checkExpectedChanges(context.Background(), decisionModel, request, []string{askForTheWorkbook}, observations)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return check, decisionModel
}

func TestTheChangeCheckIsToldWhetherAnyFileWasDelivered(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		observations []turnObservation
		wantedState  string
		isTold       bool
	}{
		{name: "left in the workspace", observations: workbookMade()[:1], wantedState: `"isAnyFileDelivered":false`, isTold: true},
		{name: "delivered", observations: workbookMade(), wantedState: `"isAnyFileDelivered":true`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, decisionModel := unmetWorkbookCheck(t, testCase.observations, changeGapWorkLeft)

			state, _ := json.Marshal(decisionModel.requests[0].State)
			asked, _ := json.Marshal(decisionModel.requests[0].Questions)
			gaps, _ := json.Marshal(decisionModel.requests[1].Questions)
			if !strings.Contains(string(state), testCase.wantedState) || strings.Contains(string(asked), "no file has reached the user") != testCase.isTold {
				t.Fatalf("expected %s and told=%v, got %s %s", testCase.wantedState, testCase.isTold, state, asked)
			}
			if strings.Contains(string(gaps), changeGapFileDelivery) != testCase.isTold {
				t.Fatalf("expected delivery offered as what is missing only when nothing was delivered, got %s", gaps)
			}
		})
	}
}

func TestWorkWaitingOnlyForDeliveryIsToldHowAFileReachesThePerson(t *testing.T) {
	check, _ := unmetWorkbookCheck(t, workbookMade()[:1], changeGapFileDelivery)

	if message := unmetChangesMessage(check); !strings.Contains(message, "call reply and name its path in attachments") || strings.Contains(message, "what was done does not carry it out") {
		t.Fatalf("expected the work told to attach the file it made, got %q", message)
	}
}

func TestAReplyWhoseFileWasNeverDeliveredSaysSo(t *testing.T) {
	check, _ := unmetWorkbookCheck(t, workbookMade()[:1], changeGapFileDelivery)
	rewrite := finishReplyRewrite{unmet: changesOnlyWorkCanFinish(check), awaiting: check.AwaitsRequester, undelivered: check.AwaitsDelivery}

	prompt := buildFinishReplyRewritePrompt(AgentTurnRequest{Prompt: askForTheWorkbook}, "거래처 목록을 첨부했습니다.", rewrite)

	if len(rewrite.unmet) != 0 || !rewrite.isNeeded() || !strings.Contains(prompt, "the file is not attached") {
		t.Fatalf("expected the reply told to say the file is not attached, got %q", prompt)
	}
}

func refusedWorkbook(t *testing.T, gap string) []turnObservation {
	t.Helper()
	made := workbookMade()[:1]
	check, _ := unmetWorkbookCheck(t, made, gap)
	refusal := completionGateResult{Message: unmetChangesMessage(check), EvidenceKind: evidenceKindExpectedResult, IsChangeCheckUnmet: true, ChangeCheck: &check}
	return append(made, completionGateObservation(len(made)+1, refusal, kernelFileToolSet(), made))
}

func TestACallIsRequiredOnlyWhileAFinishedFileIsOwed(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		observations []turnObservation
		isRequired   bool
	}{
		{name: "not refused yet", observations: workbookMade()[:1]},
		{name: "refused for work left", observations: refusedWorkbook(t, changeGapWorkLeft)},
		{name: "refused for delivery", observations: refusedWorkbook(t, changeGapFileDelivery), isRequired: true},
		{name: "delivered after the refusal", observations: append(refusedWorkbook(t, changeGapFileDelivery), workbookMade()[1])},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			state := agentTaskState{Request: AgentTurnRequest{Prompt: askForTheWorkbook, ToolSet: kernelFileToolSet()}, Observations: testCase.observations}

			request := nativeAgentActionRequestFor(t, state)

			if (string(request.ToolChoice) == `"required"`) != testCase.isRequired {
				t.Fatalf("expected a call required=%v, got tool_choice %q", testCase.isRequired, request.ToolChoice)
			}
		})
	}
}

type plainTextThenReplyLanguageModel struct {
	alwaysSilentLanguageModel
	actionRequests []model.ChatCompletionRequest
}

func (languageModel *plainTextThenReplyLanguageModel) GenerateStructuredResponse(context.Context, model.StructuredResponseRequest) (model.StructuredResponse, error) {
	return model.StructuredResponse{Content: expectedChangesDocument(askForTheWorkbook)}, nil
}

func (languageModel *plainTextThenReplyLanguageModel) GenerateChatCompletion(_ context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	languageModel.actionRequests = append(languageModel.actionRequests, request)
	switch len(languageModel.actionRequests) {
	case 1:
		return nativeAgentActionChatResponse(toolcontract.BashToolName, `{"command":"python3 make_list.py ~/documents/clients.xlsx"}`), nil
	case 2:
		return model.ChatCompletionResponse{FinishReason: "stop", Message: model.ChatCompletionMessage{Role: "assistant", Content: "거래처 목록을 첨부했습니다."}}, nil
	default:
		return nativeAgentActionChatResponse("reply", `{"final":true,"message":"거래처 목록입니다.","attachments":[{"path":"~/documents/clients.xlsx","filename":"clients.xlsx"}],"goalStatus":"satisfied","goalSatisfied":true}`), nil
	}
}

func toolSetDeliveringTheWorkbook() *toolcontract.ToolSet {
	toolSet := kernelFileToolSet()
	fileDeliver, _ := toolSet.ToolDefinition(toolcontract.FileDeliverToolName)
	delivered := workbookMade()[1]
	registerTestTool(toolSet, fileDeliver, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		path, _ := json.Marshal(map[string]string{"path": delivered.Attachments[0].DevicePath})
		result := toolcontract.ToolSuccessData("files delivered", path)
		result.Effects = delivered.Effects
		result.Attachments = delivered.Attachments
		return result, nil
	})
	return toolSet
}

func TestAFileAnnouncedInPlainTextGoesOutWithTheReplyThatFollows(t *testing.T) {
	languageModel := &plainTextThenReplyLanguageModel{}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: 8})
	services.runner.UseDecisionModel(undeliveredUntilAttachedDecisionModel{})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            askForTheWorkbook,
		ToolSet:           toolSetDeliveringTheWorkbook(),
	})

	if errorValue != nil || len(result.Attachments) != 1 || result.FinishMessage != "거래처 목록입니다." {
		t.Fatalf("expected the workbook sent with the second reply, got %v %+v", errorValue, result)
	}
	if len(languageModel.actionRequests) != 3 || len(languageModel.actionRequests[1].ToolChoice) != 0 || string(languageModel.actionRequests[2].ToolChoice) != `"required"` {
		t.Fatalf("expected a call required only after the refusal, got %d requests", len(languageModel.actionRequests))
	}
}

type undeliveredUntilAttachedDecisionModel struct{}

func (undeliveredUntilAttachedDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	state, _ := json.Marshal(request.State)
	carriedOut := 0.1
	if strings.Contains(string(state), `"isAnyFileDelivered":true`) {
		carriedOut = 0.9
	}
	scripted := &scriptedDecisionModel{noul: map[string]float64{"expected0": carriedOut}, choice: map[string]string{"gap0": changeGapFileDelivery}}
	return scripted.Decide(ctx, request)
}
