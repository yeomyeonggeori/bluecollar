package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	pageAddress    = "https://portfolio.example/p/1"
	publishedReply = "보고서 페이지를 올렸습니다."
	rewrittenReply = "보고서 페이지를 올렸습니다. " + pageAddress
	publishAReport = "보고서 페이지를 올려줘"
	spaciousLimit  = 40
)

type closingModel struct {
	expected       []string
	respond        func(actionCount int) model.ChatCompletionResponse
	actionCount    int
	rewritePrompts []string
}

func (languageModel *closingModel) GenerateResponse(context.Context, string) (string, error) {
	return "", nil
}

func (languageModel *closingModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	if request.StructuredOutputSchema.Name == expectedChangesSchemaName {
		return model.StructuredResponse{Content: expectedChangesDocument(languageModel.expected...)}, nil
	}
	return model.StructuredResponse{}, nil
}

func (languageModel *closingModel) GenerateChatCompletion(_ context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if request.SchemaName != agentActionSchemaName {
		languageModel.rewritePrompts = append(languageModel.rewritePrompts, request.Messages[0].Content)
		return spokenResponse(rewrittenReply), nil
	}
	languageModel.actionCount++
	return languageModel.respond(languageModel.actionCount), nil
}

func spokenResponse(words string) model.ChatCompletionResponse {
	return model.ChatCompletionResponse{FinishReason: "stop", Message: model.ChatCompletionMessage{Role: "assistant", Content: words}}
}

func finalReplyResponse(words string, goalSatisfied bool) model.ChatCompletionResponse {
	return controlActionResponse("reply", fmt.Sprintf(`{"final":true,"message":%q,"goalStatus":"satisfied","goalSatisfied":%t,"reasoning":""}`, words, goalSatisfied))
}

func calledToolResponse(toolName string, input string) model.ChatCompletionResponse {
	return controlActionResponse(model.CallToolName, fmt.Sprintf(`{"tool":%q,"input":%s,"reasoning":""}`, toolName, input))
}

func closingRequest(prompt string, toolSet *toolcontract.ToolSet) AgentTurnRequest {
	return AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{RequesterPersonID: "person-1"},
		ConversationID:    "conversation-1",
		Prompt:            prompt,
		ToolSet:           toolSet,
		PinnedToolNames:   toolSet.ListToolNames(),
	}
}

func publishingToolSet(publishCount *int) *toolcontract.ToolSet {
	definition := canonicalLinkToolDefinition("page_publish")
	definition.SideEffectClass = toolcontract.ToolSideEffectStateChange
	toolSet := newTestToolSet([]string{definition.Name})
	registerTestTool(toolSet, definition, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		*publishCount++
		return canonicalLinkToolResult(pageAddress), nil
	})
	return toolSet
}

func lookingToolSet() *toolcontract.ToolSet {
	definition := testToolDescriptor("task_list")
	definition.SideEffectClass = toolcontract.ToolSideEffectRead
	definition.InputSchema = json.RawMessage(`{"type":"object","properties":{"page":{"type":"integer"}},"required":["page"],"additionalProperties":false}`)
	definition.OutputSchema = json.RawMessage(`{"type":"object"}`)
	definition.ResultContract = &toolcontract.ToolResultContract{Schema: definition.OutputSchema}
	toolSet := toolcontract.NewToolSet([]string{definition.Name, "task_delete"})
	registerTestTool(toolSet, taskDeleteToolDefinition(), func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return toolcontract.ToolResult{}, errors.New("this turn deletes nothing")
	})
	registerTestTool(toolSet, definition, func(_ context.Context, invocation toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return toolcontract.ToolSuccessData("listed "+string(invocation.Input), invocation.Input), nil
	})
	return toolSet
}

func TestAReplyThatLeavesOutTheLinkIsCompletedWithoutSendingTheWorkBack(t *testing.T) {
	for name, reply := range map[string]model.ChatCompletionResponse{
		"by the reply tool": finalReplyResponse(publishedReply, true),
		"in plain text":     spokenResponse(publishedReply),
	} {
		t.Run(name, func(t *testing.T) {
			publishCount := 0
			languageModel := &closingModel{respond: func(actionCount int) model.ChatCompletionResponse {
				if actionCount == 1 {
					return calledToolResponse("page_publish", "{}")
				}
				return reply
			}}
			services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: spaciousLimit, MaxToolCallCount: spaciousLimit})

			result, errorValue := services.runner.RunTurn(context.Background(), closingRequest(publishAReport, publishingToolSet(&publishCount)))

			if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusCompleted {
				t.Fatalf("the page is up, so the run is complete, got %v %+v", errorValue, result.TaskRun)
			}
			if languageModel.actionCount != 2 || publishCount != 1 {
				t.Fatalf("words alone were missing, so no step should follow the reply, got %d actions and %d publishes", languageModel.actionCount, publishCount)
			}
			if len(languageModel.rewritePrompts) != 1 || !strings.Contains(languageModel.rewritePrompts[0], pageAddress) || result.FinishMessage != rewrittenReply {
				t.Fatalf("expected the reply rewritten once with the address, got %q from %q", result.FinishMessage, languageModel.rewritePrompts)
			}
		})
	}
}

func TestAReplyRefusedOverFactsThatKeepChangingStillEnds(t *testing.T) {
	languageModel := &closingModel{expected: []string{deleteOldTask}, respond: func(actionCount int) model.ChatCompletionResponse {
		if actionCount%2 == 1 {
			return calledToolResponse("task_list", fmt.Sprintf(`{"page":%d}`, actionCount))
		}
		return finalReplyResponse(deletionReply, true)
	}}
	decisionModel := &scriptedDecisionModel{noul: map[string]float64{changeQuestionKey(0): 0.1}, choice: map[string]string{changeGapQuestionKey(0): changeGapWorkLeft}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: spaciousLimit, MaxToolCallCount: spaciousLimit})
	services.runner.UseDecisionModel(decisionModel)

	result, errorValue := services.runner.RunTurn(context.Background(), closingRequest("오래된 작업을 삭제해줘", lookingToolSet()))

	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != workLeftUndoneReason {
		t.Fatalf("expected the run to end with its work left undone, got %v %+v", errorValue, result.TaskRun)
	}
	if judgements := decisionModel.carriedOutJudgements(); judgements != sendBacksPerGap+1 {
		t.Fatalf("every lookup changes what is judged, so only counting the send-backs ends this turn; got %d judgements over %d actions", judgements, languageModel.actionCount)
	}
	if result.UserNotice != rewrittenReply || result.FinishMessage != "" {
		t.Fatalf("expected the rewritten reply as the notice of an unfinished run, got notice %q and finish %q", result.UserNotice, result.FinishMessage)
	}
}

func refusalOverUnmet(observationIndex int, unmet ...string) turnObservation {
	return completionGateObservation(observationIndex, completionGateResult{Message: "not done", EvidenceKind: evidenceKindExpectedResult, ChangeCheck: &changeCheck{Unmet: unmet}}, nil, nil)
}

func TestAGapThatShrinksIsSentBackAgain(t *testing.T) {
	overOne := completionGateResult{EvidenceKind: evidenceKindExpectedResult, ChangeCheck: &changeCheck{Unmet: []string{"a"}}}
	overBoth := completionGateResult{EvidenceKind: evidenceKindExpectedResult, ChangeCheck: &changeCheck{Unmet: []string{"a", "b"}}}
	refusedOverBoth := []turnObservation{refusalOverUnmet(1, "a", "b"), refusalOverUnmet(2, "a", "b")}

	if count := timesSentBackOver(overBoth, refusedOverBoth); count != 2 {
		t.Fatalf("expected both refusals counted against a gap that did not shrink, got %d", count)
	}
	if count := timesSentBackOver(overOne, refusedOverBoth); count != 0 {
		t.Fatalf("one of two changes was made since, so the rest is sent back afresh, got %d", count)
	}
	if count := timesSentBackOver(completionGateResult{EvidenceKind: evidenceKindAttachmentValid}, refusedOverBoth); count != 0 {
		t.Fatalf("a different kind of gap has never been sent back, got %d", count)
	}
}

func TestAReplyThatNeverClaimsTheWorkIsDoneEndsBlocked(t *testing.T) {
	languageModel := &closingModel{respond: func(int) model.ChatCompletionResponse { return finalReplyResponse("아직 못 했습니다.", false) }}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: spaciousLimit, MaxToolCallCount: spaciousLimit})

	result, errorValue := services.runner.RunTurn(context.Background(), closingRequest("오래된 작업을 삭제해줘", taskDeleteToolSet()))

	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusBlocked {
		t.Fatalf("expected the run to end blocked, got %v %+v", errorValue, result.TaskRun)
	}
	if languageModel.actionCount != sendBacksPerGap+1 {
		t.Fatalf("expected the reply sent back %d times, got %d replies", sendBacksPerGap, languageModel.actionCount)
	}
	if len(languageModel.rewritePrompts) != 1 || !strings.Contains(languageModel.rewritePrompts[0], "The work ended with this unsettled") {
		t.Fatalf("expected the last reply rewritten to say what is left undone, got %q", languageModel.rewritePrompts)
	}
}

func TestAFailWithNothingInItsWayIsAskedAboutOnce(t *testing.T) {
	languageModel := &closingModel{respond: func(int) model.ChatCompletionResponse { return controlActionResponse("fail", failArguments) }}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: spaciousLimit, MaxToolCallCount: spaciousLimit})

	result, errorValue := services.runner.RunTurn(context.Background(), closingRequest("오래된 작업을 삭제해줘", taskDeleteToolSet()))

	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusFailed || languageModel.actionCount != 2 {
		t.Fatalf("expected the second fail taken at its word, got %v after %d actions: %+v", errorValue, languageModel.actionCount, result.TaskRun)
	}
	if result.UserNotice != "I could not do it." {
		t.Fatalf("the message of fail is the last word the requester reads, got %q", result.UserNotice)
	}
}

func TestAModelAskedAboutItsFailCanStillDoTheWork(t *testing.T) {
	publishCount := 0
	languageModel := &closingModel{respond: func(actionCount int) model.ChatCompletionResponse {
		switch actionCount {
		case 1:
			return controlActionResponse("fail", failArguments)
		case 2:
			return calledToolResponse("page_publish", "{}")
		}
		return finalReplyResponse(rewrittenReply, true)
	}}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxIterationCount: spaciousLimit, MaxToolCallCount: spaciousLimit})

	result, errorValue := services.runner.RunTurn(context.Background(), closingRequest(publishAReport, publishingToolSet(&publishCount)))

	if errorValue != nil || result.TaskRun.Status != agentcontract.TaskStatusCompleted || publishCount != 1 {
		t.Fatalf("expected the work done after the question, got %v with %d publishes: %+v", errorValue, publishCount, result.TaskRun)
	}
}

func TestAFailIsNotAskedAboutOnceSomethingStandsInTheWay(t *testing.T) {
	failing := spaciousTestState()
	failing.Observations = []turnObservation{failedCalendarDeleteObservation("obs-001", "event")}
	refused := spaciousTestState()
	refused.Observations = []turnObservation{refusalOverUnmet(1, "a")}
	for name, state := range map[string]agentTaskState{
		"an outstanding failure": failing,
		"a refused final reply":  refused,
		"a budget nearly spent":  wrappingUpTestState(nativeAgentActionTestState()),
	} {
		if shouldAskBeforeFailing(state) {
			t.Errorf("%s already says why the task may be impossible", name)
		}
	}
	if !shouldAskBeforeFailing(spaciousTestState()) {
		t.Error("a turn that has tried nothing must be asked before it gives up")
	}
}

func TestATerminalReplyThatLeavesOutTheLinkIsGivenIt(t *testing.T) {
	languageModel := &closingModel{}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{})
	toolSet, published := canonicalLinkObservation("document_share", pageAddress)
	request := closingRequest(publishAReport, toolSet)
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", publishAReport)
	state := agentTaskState{TaskRunID: taskRun.TaskRunID, Request: request, Observations: []turnObservation{published}}
	reply := satisfiedFinishDocument(publishedReply)
	reply.FailureResolution = failureResolutionNoToolFallback

	result, isComplete, reason := services.runner.completeTerminalNoToolsFinish(context.Background(), taskRun.TaskRunID, taskRun.TaskRunID+":turn-001", request, &state, reply)

	if !isComplete || firstNonEmptyString(result.FinishMessage, result.UserNotice) != rewrittenReply {
		t.Fatalf("expected the last reply given its address, got %q (%s)", firstNonEmptyString(result.FinishMessage, result.UserNotice), reason)
	}
}

func TestConfirmedChangesOutrankTheClaimAndNothingElse(t *testing.T) {
	services := newTurnRunnerTestServices(&closingModel{expected: []string{deleteOldTask}}, TurnOptions{})
	services.runner.UseDecisionModel(&scriptedDecisionModel{noul: map[string]float64{changeQuestionKey(0): 0.97}})
	request := closingRequest("오래된 작업을 삭제해줘", taskDeleteToolSet())
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", request.Prompt)
	for name, expectation := range map[string]struct {
		gap              completionGateResult
		leavesWorkUndone bool
	}{
		"what the reply claims":     {gap: completionGateResult{Message: "a final reply requires goalStatus=satisfied"}},
		"a delivery that failed":    {gap: completionGateResult{Message: "delivery failed", EvidenceKind: evidenceKindAttachment}, leavesWorkUndone: true},
		"a file that does not open": {gap: completionGateResult{Message: "invalid file", EvidenceKind: evidenceKindAttachmentValid}, leavesWorkUndone: true},
	} {
		closed := services.runner.closedOverItsGap(context.Background(), taskRun.TaskRunID, request, []turnObservation{deletedTaskObservation()}, expectation.gap)
		if !closed.IsSatisfied || closed.leavesWorkUndone() != expectation.leavesWorkUndone {
			t.Errorf("%s: expected work left undone to be %v, got %+v", name, expectation.leavesWorkUndone, closed)
		}
	}
}
