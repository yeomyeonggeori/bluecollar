package loop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func newTimePressureRunner() *AgentTurnRunner {
	return &AgentTurnRunner{
		options: TurnOptions{
			MaxIterationCount: 72,
			MaxToolCallCount:  30,
			MaxElapsedSecond:  int((40 * time.Minute).Seconds()),
		},
	}
}

func TestLimitPressureLevelRisesWithElapsedWhileStepsAreLow(t *testing.T) {
	runner := newTimePressureRunner()
	maxElapsed := runner.maximumWorkDuration()

	cases := []struct {
		elapsed time.Duration
		want    string
	}{
		{elapsed: 0, want: ""},
		{elapsed: time.Duration(float64(maxElapsed) * 0.4), want: ""},
		{elapsed: time.Duration(float64(maxElapsed) * 0.75), want: ""},
		{elapsed: time.Duration(float64(maxElapsed) * 0.8), want: limitPressureStageWrapUp},
		{elapsed: time.Duration(float64(maxElapsed) * 0.9), want: limitPressureStageWrapUp},
		{elapsed: time.Duration(float64(maxElapsed) * 0.95), want: limitPressureStageNarrowPalette},
	}
	for _, testCase := range cases {
		level := limitPressureStageFor(1, 0, testCase.elapsed, runner.reachableLimits(agentTaskState{}))
		if level != testCase.want {
			t.Fatalf("elapsed %s: expected level %q, got %q", testCase.elapsed, testCase.want, level)
		}
	}
}

func TestLimitPressureLevelUsesMaxOfStepAndTime(t *testing.T) {
	runner := newTimePressureRunner()
	if level := limitPressureStageFor(68, 28, 0, runner.reachableLimits(agentTaskState{})); level != limitPressureStageNarrowPalette {
		t.Fatalf("expected step pressure to still drive narrow_palette, got %q", level)
	}
	if level := limitPressureStageFor(1, 0, 38*time.Minute, runner.reachableLimits(agentTaskState{})); level != limitPressureStageNarrowPalette {
		t.Fatalf("expected elapsed pressure to drive narrow_palette, got %q", level)
	}
}

func TestExecutionEffortClockDoesNotIncludePreflightTime(t *testing.T) {
	runner := &AgentTurnRunner{options: TurnOptions{MaxElapsedSecond: 30}}

	if runner.currentEffortElapsed(context.Background(), time.Now()) {
		t.Fatal("expected a fresh execution effort budget after preflight")
	}
	if runner.currentEffortElapsed(context.Background(), time.Now().Add(-19*time.Second)) {
		t.Fatal("expected work to continue before the reserved closing window")
	}
	if !runner.currentEffortElapsed(context.Background(), time.Now().Add(-21*time.Second)) {
		t.Fatal("expected work to stop with one third of the total budget reserved for closing")
	}
}

func TestElapsedClosingDurationIsPartOfTheTotalBudget(t *testing.T) {
	testCases := []struct {
		total   time.Duration
		closing time.Duration
		work    time.Duration
	}{
		{total: -time.Second},
		{total: 0},
		{total: time.Nanosecond, work: time.Nanosecond},
		{total: time.Second, closing: time.Second / 3, work: time.Second - time.Second/3},
		{total: 3 * time.Minute, closing: time.Minute, work: 2 * time.Minute},
		{total: 10 * time.Minute, closing: time.Minute, work: 9 * time.Minute},
		{total: time.Hour, closing: time.Minute, work: 59 * time.Minute},
	}
	for _, testCase := range testCases {
		if closing := elapsedClosingDuration(testCase.total); closing != testCase.closing {
			t.Fatalf("total %s: expected closing %s, got %s", testCase.total, testCase.closing, closing)
		}
		if work := workDurationWithinTotal(testCase.total); work != testCase.work {
			t.Fatalf("total %s: expected work %s, got %s", testCase.total, testCase.work, work)
		}
	}
}

func TestElapsedClosingCompletesFromExactEvidenceBeforeReply(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("task_delete", `{"taskID":"task-1"}`, "오래된 작업을 삭제했습니다.")
	languageModel.expectedChanges = expectedChangesDocument(deleteOldTask)
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	services.runner.UseDecisionModel(&scriptedDecisionModel{noul: map[string]float64{"expected0": 0.9}})
	languageModel.observeTaskStatus = func() agentcontract.TaskStatus {
		return onlyTaskStatus(services.taskRunService, "person-1")
	}
	toolSet, toolCallCount := countedTaskDeleteToolSet()

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "오래된 작업을 삭제해줘",
		ResponseLanguage: ResponseLanguageKorean,
		ToolSet:          toolSet,
		PinnedToolNames:  toolSet.ListToolNames(),
		EffortStartedAt:  time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected elapsed completion, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusCompleted || languageModel.statusAtClosing != agentcontract.TaskStatusCompleted {
		t.Fatalf("expected completed status before closing, got result=%s closing=%s", result.TaskRun.Status, languageModel.statusAtClosing)
	}
	if result.FinishMessage != languageModel.closingReply {
		t.Fatalf("expected closing reply %q, got %q", languageModel.closingReply, result.FinishMessage)
	}
	assertSingleClosing(t, languageModel, completionReplySchemaName)
	if *toolCallCount != 1 {
		t.Fatalf("expected one pre-cutoff tool call and no post-cutoff call, got %d", *toolCallCount)
	}
	if languageModel.structuredCalls != 0 {
		t.Fatalf("expected no structured finalizer or verifier after cutoff, got %d calls", languageModel.structuredCalls)
	}
	if !taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "agent.limit_completed_from_evidence", "max_elapsed") {
		t.Fatal("expected exact-evidence completion event")
	}
}

func TestElapsedClosingBlocksBeforeReplyWhenEvidenceIsMissing(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("", "", "작업 시간이 끝나 진행 상황을 저장했습니다.")
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	languageModel.observeTaskStatus = func() agentcontract.TaskStatus {
		return onlyTaskStatus(services.taskRunService, "person-1")
	}
	toolSet := newTestCapabilityToolSet([]string{"task_add"})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:        "conversation-1",
		Prompt:                "분기 결산 운영 검토 업무를 등록해줘",
		ResponseLanguage:      ResponseLanguageKorean,
		ToolSet:               toolSet,
		PinnedToolNames:       toolSet.ListToolNames(),
		RequiredEvidenceTools: []string{"task_add"},
		EffortStartedAt:       time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected elapsed block, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
		t.Fatalf("expected max_elapsed block, got %+v", result.TaskRun)
	}
	if languageModel.statusAtClosing != agentcontract.TaskStatusBlocked {
		t.Fatalf("expected blocked status before closing, got %s", languageModel.statusAtClosing)
	}
	if result.UserNotice != languageModel.closingReply {
		t.Fatalf("expected closing notice %q, got %q", languageModel.closingReply, result.UserNotice)
	}
	assertSingleElapsedClosing(t, languageModel)
	if languageModel.structuredCalls != 0 {
		t.Fatalf("expected no structured finalizer or verifier after cutoff, got %d calls", languageModel.structuredCalls)
	}
}

func TestAnElapsedClosingThatWritesTheDeliverableIsNotSentAsTheNotice(t *testing.T) {
	writtenDeliverable := "# Lease Agreement\n\n" + strings.Repeat("The tenant shall keep the premises in good repair and return them in the same condition. ", 30)
	shortNotice := "Time ran out before the lease file was finished; nothing was delivered. Reply to continue."
	languageModel := newElapsedClosingLanguageModel("", "", writtenDeliverable)
	languageModel.laterClosingReplies = []string{shortNotice}
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	toolSet := newTestCapabilityToolSet([]string{"task_add"})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:        "conversation-1",
		Prompt:                "Draft a residential lease as a docx and send it to me.",
		ToolSet:               toolSet,
		PinnedToolNames:       toolSet.ListToolNames(),
		RequiredEvidenceTools: []string{"task_add"},
		EffortStartedAt:       time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected elapsed block, got %v", errorValue)
	}
	if strings.Contains(result.UserNotice, "The tenant shall") {
		t.Fatalf("a limit notice the model wrote as the deliverable itself went out as the notice: %q", result.UserNotice)
	}
	if result.UserNotice != shortNotice {
		t.Fatalf("expected the rewritten notice, got %q", result.UserNotice)
	}
}

func TestElapsedClosingUsesRemainingTotalBudget(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("task_delete", `{"taskID":"task-1"}`, "")
	languageModel.expectedChanges = expectedChangesDocument(deleteOldTask)
	languageModel.closingStarted = make(chan struct{})
	languageModel.blockClosing = true
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	services.runner.UseDecisionModel(&scriptedDecisionModel{noul: map[string]float64{"expected0": 0.9}})
	languageModel.observeTaskStatus = func() agentcontract.TaskStatus {
		return onlyTaskStatus(services.taskRunService, "person-1")
	}
	toolSet, _ := countedTaskDeleteToolSet()
	resultChannel := make(chan AgentTurnResult, 1)
	startedAt := time.Now()

	go func() {
		result, _ := services.runner.RunTurn(context.Background(), AgentTurnRequest{
			RequesterIdentity: RequesterIdentity{
				RequesterPersonID: "person-1",
			},
			ConversationID:  "conversation-1",
			Prompt:          "오래된 작업을 삭제해줘",
			ToolSet:         toolSet,
			PinnedToolNames: toolSet.ListToolNames(),
			EffortStartedAt: time.Now().Add(-500 * time.Millisecond),
		})
		resultChannel <- result
	}()

	select {
	case <-languageModel.closingStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected elapsed closing to start")
	}
	if !languageModel.closingHasDeadline {
		t.Fatal("expected elapsed closing to use the hard total deadline")
	}
	if languageModel.statusAtClosing != agentcontract.TaskStatusCompleted {
		t.Fatalf("expected completed status before closing, got %s", languageModel.statusAtClosing)
	}

	select {
	case result := <-resultChannel:
		if result.TaskRun.Status != agentcontract.TaskStatusCompleted {
			t.Fatalf("expected persisted completion to survive closing cancellation, got %+v", result.TaskRun)
		}
		if result.ReplySuppressed {
			t.Fatal("expected the hard deadline to fall back to a compact reply")
		}
		if result.FailureNotice.Source != "" || strings.TrimSpace(result.FinishMessage) == "" {
			t.Fatalf("expected compact completed reply, got %+v", result)
		}
		if time.Since(startedAt) > time.Second {
			t.Fatalf("expected the complete turn to stay inside the one-second total budget, took %s", time.Since(startedAt))
		}
	case <-time.After(time.Second):
		t.Fatal("expected closing to stop at the hard total deadline")
	}
	assertSingleClosing(t, languageModel, completionReplySchemaName)
}

func TestElapsedClosingTotalDeadlinePersistsRawFallback(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("", "", "")
	languageModel.closingStarted = make(chan struct{})
	languageModel.blockClosing = true
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	resultChannel := make(chan AgentTurnResult, 1)

	go func() {
		result, _ := services.runner.RunTurn(context.Background(), AgentTurnRequest{
			RequesterIdentity: RequesterIdentity{
				RequesterPersonID: "person-1",
			},
			ConversationID:   "conversation-1",
			Prompt:           "진행 상황을 정리해줘",
			ResponseLanguage: ResponseLanguageKorean,
			ToolSet:          newTestToolSet(nil),
			EffortStartedAt:  time.Now().Add(-500 * time.Millisecond),
		})
		resultChannel <- result
	}()

	select {
	case <-languageModel.closingStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected elapsed closing to start")
	}

	select {
	case result := <-resultChannel:
		if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
			t.Fatalf("expected max elapsed block, got %+v", result.TaskRun)
		}
		if result.ReplySuppressed {
			t.Fatal("expected the internal total deadline to preserve the raw fallback")
		}
		if result.FailureNotice.Source != "raw_error" || strings.TrimSpace(result.UserNotice) == "" {
			t.Fatalf("expected a compact raw failure notice, got %+v", result)
		}
		if result.TaskRun.Result != result.UserNotice {
			t.Fatalf("expected persisted fallback %q, got %q", result.UserNotice, result.TaskRun.Result)
		}
	case <-time.After(time.Second):
		t.Fatal("expected closing to stop at the hard total deadline")
	}
	assertSingleElapsedClosing(t, languageModel)
}

func TestElapsedClosingFailureDoesNotRetryOrUseLegacyFallback(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("", "", "")
	languageModel.closingError = errors.New("closing model unavailable")
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:  "conversation-1",
		Prompt:          "진행 상황을 정리해줘",
		ToolSet:         newTestToolSet(nil),
		EffortStartedAt: time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected compact fallback result, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.FailureNotice.Source != "raw_error" {
		t.Fatalf("expected persisted block with raw notice, got %+v", result)
	}
	assertSingleElapsedClosing(t, languageModel)
	if languageModel.legacyCalls != 0 || languageModel.structuredCalls != 0 {
		t.Fatalf("expected no retry or legacy path, got legacy=%d structured=%d", languageModel.legacyCalls, languageModel.structuredCalls)
	}
	if strings.TrimSpace(result.UserNotice) == "" || strings.Contains(result.UserNotice, "max_elapsed") {
		t.Fatalf("expected compact user-safe raw notice, got %q", result.UserNotice)
	}
}

func TestAgentTurnRunnerPreservesCallerCancellationBeforeEffortDeadline(t *testing.T) {
	services := newTurnRunnerTestServices(deadlineBlockingLanguageModel{}, TurnOptions{MaxElapsedSecond: 30})
	runContext, cancelRun := context.WithCancel(context.Background())
	cancelRun()

	result, errorValue := services.runner.RunTurn(runContext, AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID: "conversation-1",
		Prompt:         "취소할 작업",
		ToolSet:        newTestToolSet(nil),
	})

	if errorValue != nil {
		t.Fatalf("expected cancellation result, got %v", errorValue)
	}
	if result.TaskRun.Status == agentcontract.TaskStatusFailed {
		t.Fatalf("expected caller cancellation to leave the outcome to whoever cancelled it, got %+v", result.TaskRun)
	}
	if strings.TrimSpace(result.ReplySuppressionReason) == "" {
		t.Fatal("expected caller cancellation to say why nothing is being sent")
	}
	if result.TaskRun.FailureReason == "max_elapsed" {
		t.Fatalf("expected caller cancellation to remain distinct from max_elapsed, got %+v", result.TaskRun)
	}
	if taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "agent.limit_stop", "max_elapsed") {
		t.Fatal("expected no max_elapsed stop event for caller cancellation")
	}
}

func TestAgentTurnRunnerPreservesCallerDeadlineBeforeEffortDeadline(t *testing.T) {
	services := newTurnRunnerTestServices(deadlineBlockingLanguageModel{}, TurnOptions{MaxElapsedSecond: 30})
	runContext, cancelRun := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelRun()

	result, errorValue := services.runner.RunTurn(runContext, AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID: "conversation-1",
		Prompt:         "시간 제한 전에 취소할 작업",
		ToolSet:        newTestToolSet(nil),
	})

	if errorValue != nil {
		t.Fatalf("expected caller deadline result, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusFailed {
		t.Fatalf("expected caller deadline to end the task run, got %+v", result.TaskRun)
	}
	if strings.TrimSpace(result.UserNotice) == "" {
		t.Fatal("expected caller deadline to tell the requester something")
	}
	if result.TaskRun.FailureReason == "max_elapsed" {
		t.Fatalf("expected caller deadline to remain distinct from max_elapsed, got %+v", result.TaskRun)
	}
	if taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "agent.limit_stop", "max_elapsed") {
		t.Fatal("expected no max_elapsed stop event for caller deadline")
	}
}

func TestAgentTurnRunnerCancelsToolCallAtExecutionEffortDeadline(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("slow_tool", `{}`, "작업 시간이 끝나 진행 상황을 저장했습니다.")
	services := newTurnRunnerTestServices(languageModel, TurnOptions{MaxElapsedSecond: 1})
	toolSet := newTestToolSet([]string{"slow_tool"})
	toolCancelled := make(chan struct{})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "slow_tool"}, func(toolContext context.Context, _ toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		<-toolContext.Done()
		close(toolCancelled)
		return toolcontract.ToolFailureResult(toolcontract.FailureExternalService, toolcontract.FailureCodes.OperationFailed, "slow_tool", toolContext.Err().Error()), nil
	})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:  "conversation-1",
		Prompt:          "bounded tool call",
		ToolSet:         toolSet,
		PinnedToolNames: toolSet.ListToolNames(),
		EffortStartedAt: time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected bounded limit result, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
		t.Fatalf("expected max_elapsed block, got %+v", result.TaskRun)
	}
	select {
	case <-toolCancelled:
	default:
		t.Fatal("expected in-progress tool call to receive the effort cutoff")
	}
	if languageModel.actionCalls != 1 {
		t.Fatalf("expected no post-cutoff action call, got %d", languageModel.actionCalls)
	}
	assertSingleElapsedClosing(t, languageModel)
}

func TestMaxIterationsClosingDefersToElapsedClosing(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("task_add", `{"title":"분기 결산 운영 검토"}`, "작업 시간이 끝나 진행 상황을 저장했습니다.")
	languageModel.blockStructured = true
	services := newTurnRunnerTestServices(languageModel, TurnOptions{
		MaxIterationCount: 1,
		MaxToolCallCount:  4,
		MaxElapsedSecond:  1,
	})
	toolSet := newTestCapabilityToolSet([]string{"task_add"})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "task_add"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess(`{"taskID":"task-1"}`), nil
	})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "분기 결산 운영 검토 업무를 등록해줘",
		ResponseLanguage: ResponseLanguageKorean,
		ToolSet:          toolSet,
		PinnedToolNames:  toolSet.ListToolNames(),
		EffortStartedAt:  time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected elapsed result, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
		t.Fatalf("expected max_elapsed to own the terminal result, got %+v", result.TaskRun)
	}
	if languageModel.structuredCalls == 0 {
		t.Fatal("expected max-iterations finalization to be interrupted by the effort deadline")
	}
	assertSingleElapsedClosing(t, languageModel)
}

func TestMaxToolCallsClosingDefersToElapsedClosing(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("", "", "작업 시간이 끝나 진행 상황을 저장했습니다.")
	languageModel.actionToolNames = []string{"first_tool", "second_tool"}
	languageModel.actionToolInputs = []string{`{"value":"first"}`, `{"value":"second"}`}
	languageModel.blockStructured = true
	services := newTurnRunnerTestServices(languageModel, TurnOptions{
		MaxIterationCount: 4,
		MaxToolCallCount:  1,
		MaxElapsedSecond:  1,
	})
	toolSet := newTestCapabilityToolSet([]string{"first_tool", "second_tool"})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "first_tool"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess(`{"status":"recorded"}`), nil
	})
	registerTestTool(toolSet, toolcontract.ToolDefinition{Name: "second_tool"}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		t.Fatal("expected the tool-call limit before second tool execution")
		return toolcontract.ToolResult{}, nil
	})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:   "conversation-1",
		Prompt:           "두 단계 업무를 처리해줘",
		ResponseLanguage: ResponseLanguageKorean,
		ToolSet:          toolSet,
		PinnedToolNames:  toolSet.ListToolNames(),
		EffortStartedAt:  time.Now().Add(-500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatalf("expected elapsed result, got %v", errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
		t.Fatalf("expected max_elapsed to own the terminal result, got %+v", result.TaskRun)
	}
	assertSingleElapsedClosing(t, languageModel)
}

func assertSingleElapsedClosing(t *testing.T, languageModel *elapsedClosingLanguageModel) {
	t.Helper()
	assertSingleClosing(t, languageModel, elapsedReplySchemaName)
}

func assertSingleClosing(t *testing.T, languageModel *elapsedClosingLanguageModel, schemaName string) {
	t.Helper()
	if languageModel.closingCalls != 1 {
		t.Fatalf("expected exactly one elapsed closing call, got %d", languageModel.closingCalls)
	}
	if languageModel.closingRequest.SchemaName != schemaName {
		t.Fatalf("expected %s schema provenance, got %q", schemaName, languageModel.closingRequest.SchemaName)
	}
	if len(languageModel.closingRequest.Tools) != 0 || len(languageModel.closingRequest.ToolChoice) != 0 || languageModel.closingRequest.ParallelToolCalls {
		t.Fatalf("expected no-tools closing request, got %+v", languageModel.closingRequest)
	}
}

func onlyTaskStatus(taskRunService *taskstate.TaskRunService, personID string) agentcontract.TaskStatus {
	taskRuns := taskRunService.ListTaskRunByPersonID(personID)
	if len(taskRuns) != 1 {
		return ""
	}
	return taskRuns[0].Status
}

type deadlineBlockingLanguageModel struct{}

func (deadlineBlockingLanguageModel) GenerateResponse(responseContext context.Context, _ string) (string, error) {
	<-responseContext.Done()
	return "", responseContext.Err()
}

func (deadlineBlockingLanguageModel) GenerateStructuredResponse(responseContext context.Context, _ model.StructuredResponseRequest) (model.StructuredResponse, error) {
	<-responseContext.Done()
	return model.StructuredResponse{}, responseContext.Err()
}

type elapsedClosingLanguageModel struct {
	actionToolName      string
	actionToolInput     string
	actionToolNames     []string
	actionToolInputs    []string
	closingReply        string
	laterClosingReplies []string
	expectedChanges     string
	closingError        error
	closingStarted      chan struct{}
	blockClosing        bool
	blockStructured     bool
	observeTaskStatus   func() agentcontract.TaskStatus
	statusAtClosing     agentcontract.TaskStatus
	closingHasDeadline  bool
	closingRequest      model.ChatCompletionRequest
	actionCalls         int
	closingCalls        int
	structuredCalls     int
	legacyCalls         int
}

func newElapsedClosingLanguageModel(actionToolName string, actionToolInput string, closingReply string) *elapsedClosingLanguageModel {
	return &elapsedClosingLanguageModel{
		actionToolName:  actionToolName,
		actionToolInput: actionToolInput,
		closingReply:    closingReply,
	}
}

func (languageModel *elapsedClosingLanguageModel) GenerateResponse(context.Context, string) (string, error) {
	languageModel.legacyCalls++
	return "", errors.New("legacy response path is not allowed")
}

func (languageModel *elapsedClosingLanguageModel) GenerateStructuredResponse(responseContext context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	if request.StructuredOutputSchema.Name == expectedChangesSchemaName {
		return model.StructuredResponse{Content: cmp.Or(languageModel.expectedChanges, `{"expectedChanges":[]}`)}, nil
	}
	languageModel.structuredCalls++
	if languageModel.blockStructured {
		<-responseContext.Done()
		return model.StructuredResponse{}, responseContext.Err()
	}
	return model.StructuredResponse{}, errors.New("structured path is not allowed after elapsed cutoff")
}

func (languageModel *elapsedClosingLanguageModel) GenerateChatCompletion(responseContext context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	if strings.HasPrefix(request.SchemaName, elapsedReplySchemaName) || request.SchemaName == completionReplySchemaName {
		return languageModel.generateElapsedClosing(responseContext, request)
	}
	if request.SchemaName != agentActionSchemaName {
		return model.ChatCompletionResponse{}, errors.New("unexpected chat schema")
	}
	languageModel.actionCalls++
	actionIndex := languageModel.actionCalls - 1
	if actionIndex < len(languageModel.actionToolNames) {
		return model.ChatCompletionResponse{
			FinishReason: "tool_calls",
			Message: model.ChatCompletionMessage{
				Role:      "assistant",
				ToolCalls: []model.ChatCompletionToolCall{nativeAgentActionToolCall(languageModel.actionToolNames[actionIndex], languageModel.actionToolInputs[actionIndex])},
			},
		}, nil
	}
	if languageModel.actionCalls == 1 && languageModel.actionToolName != "" {
		return model.ChatCompletionResponse{
			FinishReason: "tool_calls",
			Message: model.ChatCompletionMessage{
				Role:      "assistant",
				ToolCalls: []model.ChatCompletionToolCall{nativeAgentActionToolCall(languageModel.actionToolName, languageModel.actionToolInput)},
			},
		}, nil
	}
	<-responseContext.Done()
	return model.ChatCompletionResponse{}, responseContext.Err()
}

func (languageModel *elapsedClosingLanguageModel) generateElapsedClosing(responseContext context.Context, request model.ChatCompletionRequest) (model.ChatCompletionResponse, error) {
	languageModel.closingCalls++
	languageModel.closingRequest = request
	_, languageModel.closingHasDeadline = responseContext.Deadline()
	if languageModel.observeTaskStatus != nil {
		languageModel.statusAtClosing = languageModel.observeTaskStatus()
	}
	if languageModel.closingStarted != nil {
		close(languageModel.closingStarted)
	}
	if languageModel.blockClosing {
		<-responseContext.Done()
		return model.ChatCompletionResponse{}, responseContext.Err()
	}
	if languageModel.closingError != nil {
		return model.ChatCompletionResponse{}, languageModel.closingError
	}
	reply := languageModel.closingReply
	if laterIndex := languageModel.closingCalls - 2; laterIndex >= 0 && laterIndex < len(languageModel.laterClosingReplies) {
		reply = languageModel.laterClosingReplies[laterIndex]
	}
	return model.ChatCompletionResponse{
		FinishReason: "stop",
		Message:      model.ChatCompletionMessage{Role: "assistant", Content: reply},
	}, nil
}

func TestEstimateRemainingToolCallCountUsesObservedAverageLatency(t *testing.T) {
	cases := []struct {
		name                   string
		elapsed                time.Duration
		maxElapsed             time.Duration
		completedToolCallCount int
		want                   int
	}{
		{name: "no history yet", elapsed: 0, maxElapsed: 10 * time.Minute, completedToolCallCount: 0, want: defaultRemainingCallEstimate},
		{name: "no completed calls", elapsed: 5 * time.Minute, maxElapsed: 10 * time.Minute, completedToolCallCount: 0, want: defaultRemainingCallEstimate},
		{name: "no elapsed limit", elapsed: 5 * time.Minute, maxElapsed: 0, completedToolCallCount: 5, want: defaultRemainingCallEstimate},
		{name: "floors at one when budget nearly exhausted", elapsed: 39 * time.Minute, maxElapsed: 40 * time.Minute, completedToolCallCount: 20, want: minimumRemainingCallEstimate},
		{name: "floors at one when budget already exhausted", elapsed: 41 * time.Minute, maxElapsed: 40 * time.Minute, completedToolCallCount: 20, want: minimumRemainingCallEstimate},
		{name: "caps at five for a fast-running task", elapsed: time.Minute, maxElapsed: 40 * time.Minute, completedToolCallCount: 10, want: maximumRemainingCallEstimate},
		{name: "computes from observed average pace", elapsed: 36 * time.Minute, maxElapsed: 40 * time.Minute, completedToolCallCount: 36, want: 4},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			estimate := estimateRemainingToolCallCount(testCase.elapsed, testCase.maxElapsed, testCase.completedToolCallCount)
			if estimate != testCase.want {
				t.Fatalf("expected estimate %d, got %d", testCase.want, estimate)
			}
		})
	}
}

func TestLimitPressureWarningInjectsSingleWrapUpMessageAtEightyPercent(t *testing.T) {
	runner := &AgentTurnRunner{options: TurnOptions{
		MaxIterationCount: 72,
		MaxToolCallCount:  30,
		MaxElapsedSecond:  int((40 * time.Minute).Seconds()),
	}}
	sentWarnings := map[string]bool{}

	belowThreshold := runner.nextLimitPressureWarning(agentTaskState{}, 1, 5, 30*time.Minute, 1, sentWarnings)
	if belowThreshold != nil {
		t.Fatalf("expected no warning below 80%% elapsed, got %+v", belowThreshold)
	}

	warning := runner.nextLimitPressureWarning(agentTaskState{}, 1, 10, 34*time.Minute, 1, sentWarnings)
	if warning == nil || warning.Stage != limitPressureStageWrapUp {
		t.Fatalf("expected wrap_up warning at 80%% elapsed, got %+v", warning)
	}
	if warning.Observation == nil {
		t.Fatal("expected the wrap_up stage to inject an observation")
	}
	if !strings.Contains(warning.Observation.ContentText(), "Budget check: roughly") {
		t.Fatalf("expected the runtime-computed remaining call estimate in the message, got %q", warning.Observation.ContentText())
	}
	sentWarnings[warning.Stage] = true

	repeat := runner.nextLimitPressureWarning(agentTaskState{}, 1, 11, 35*time.Minute, 1, sentWarnings)
	if repeat != nil {
		t.Fatalf("expected the wrap_up warning to fire only once, got %+v", repeat)
	}
}

func TestLimitPressureWarningNarrowsPaletteWithoutTextAtNinetyTwoPercent(t *testing.T) {
	runner := &AgentTurnRunner{options: TurnOptions{
		MaxIterationCount: 72,
		MaxToolCallCount:  30,
		MaxElapsedSecond:  int((40 * time.Minute).Seconds()),
	}}
	sentWarnings := map[string]bool{limitPressureStageWrapUp: true}

	warning := runner.nextLimitPressureWarning(agentTaskState{}, 1, 12, 38*time.Minute, 1, sentWarnings)
	if warning == nil || warning.Stage != limitPressureStageNarrowPalette {
		t.Fatalf("expected narrow_palette warning at 92%% elapsed, got %+v", warning)
	}
	if warning.Observation != nil {
		t.Fatalf("expected no injected text at the narrow_palette stage, got %q", warning.Observation.ContentText())
	}
	if warning.EventBody["stage"] != limitPressureStageNarrowPalette {
		t.Fatalf("expected the ledger event to record the stage, got %+v", warning.EventBody)
	}
	if _, hasEstimate := warning.EventBody["remainingCallEstimate"]; !hasEstimate {
		t.Fatalf("expected the ledger event to record remainingCallEstimate, got %+v", warning.EventBody)
	}
}

func TestRequestForStepNarrowsActionPaletteAtNinetyTwoPercentElapsed(t *testing.T) {
	runner := &AgentTurnRunner{options: TurnOptions{
		MaxIterationCount: 72,
		MaxToolCallCount:  30,
		MaxElapsedSecond:  int((40 * time.Minute).Seconds()),
	}}
	toolSet := newTestCapabilityToolSet([]string{"file_read", toolcontract.FileDeliverToolName})
	request := AgentTurnRequest{
		ToolSet:         toolSet,
		PinnedToolNames: []string{"file_read", toolcontract.FileDeliverToolName},
		OutcomeContract: OutcomeContract{ArtifactRequirement: ArtifactRequirementRequired},
	}

	belowNarrowStage := agentTaskState{IterationCount: 1, ToolCallCount: 5}
	request.EffortStartedAt = time.Now().Add(-30 * time.Minute)
	beforeNarrowing := runner.requestForStep(context.Background(), request, &belowNarrowStage)
	exploratoryToolNames := beforeNarrowing.ToolSet.ListToolNames()
	if !stringSliceContains(exploratoryToolNames, "file_read") || !stringSliceContains(exploratoryToolNames, toolcontract.FileDeliverToolName) {
		t.Fatalf("expected the full working set below the narrow stage, got %v", exploratoryToolNames)
	}

	atNarrowStage := agentTaskState{IterationCount: 1, ToolCallCount: 12}
	request.EffortStartedAt = time.Now().Add(-38 * time.Minute)
	afterNarrowing := runner.requestForStep(context.Background(), request, &atNarrowStage)
	narrowedToolNames := afterNarrowing.ToolSet.ListToolNames()
	if stringSliceContains(narrowedToolNames, "file_read") {
		t.Fatalf("expected exploration tools dropped at the narrow_palette stage, got %v", narrowedToolNames)
	}
	if !stringSliceContains(narrowedToolNames, toolcontract.FileDeliverToolName) {
		t.Fatalf("expected the delivery-required tool retained at the narrow_palette stage, got %v", narrowedToolNames)
	}

	actionTools := actionToolsForToolSet(t, afterNarrowing.ToolSet, actionMenu{canReply: true, canFail: true})
	if !hasActionTool(actionTools, "reply") {
		t.Fatalf("expected the reply action to remain available at the narrow_palette stage, got %s", actionToolsDocument(t, actionTools))
	}
	if !hasActionTool(actionTools, "fail") {
		t.Fatalf("expected the fail action to remain available at the narrow_palette stage, got %s", actionToolsDocument(t, actionTools))
	}
	if hasActionTool(actionTools, "file_read") {
		t.Fatalf("expected no tool for the dropped exploration tool, got %s", actionToolsDocument(t, actionTools))
	}
}

func TestALowLevelGuessGetsOneGrantOfTheNextLevel(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	highProfile := TaskLevelProfileForLevel(TaskLevelHigh)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  mediumProfile.MaxToolCallCount,
		MaxIterationCount: mediumProfile.MaxIterationCount,
	})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}
	beforeElapsedSecond := services.runner.options.MaxElapsedSecond

	if !services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("a task that ran out of budget with work left is reporting a guess, not an answer")
	}
	if services.runner.options.MaxToolCallCount != highProfile.MaxToolCallCount || services.runner.options.MaxIterationCount != highProfile.MaxIterationCount {
		t.Fatalf("both ceilings describe one guess and have to move together, got %d calls and %d steps", services.runner.options.MaxToolCallCount, services.runner.options.MaxIterationCount)
	}
	if services.runner.options.MaxElapsedSecond <= beforeElapsedSecond {
		t.Fatalf("a level is three numbers, and raising two of them hands the turn work it has no time to do: %d seconds then %d", beforeElapsedSecond, services.runner.options.MaxElapsedSecond)
	}
	if services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("a ceiling any agent can raise twice is not a ceiling")
	}
}

func TestABudgetTheHostChoseIsTheHostsNumber(t *testing.T) {
	services := newTurnRunnerTestServices(nil, TurnOptions{MaxToolCallCount: 1, MaxIterationCount: 4})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}

	if services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("a host that asked for one tool call meant one")
	}
}

func TestTheTopLevelHasNothingToBeRaisedTo(t *testing.T) {
	maxProfile := TaskLevelProfileForLevel(TaskLevelMax)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  maxProfile.MaxToolCallCount,
		MaxIterationCount: maxProfile.MaxIterationCount,
	})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMax}}

	if services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("the largest level is the largest budget, and inventing one above it is not a grant")
	}
}

func TestAGrantRaisesTheClockWithTheCounts(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  mediumProfile.MaxToolCallCount,
		MaxIterationCount: mediumProfile.MaxIterationCount,
		MaxElapsedSecond:  451,
	})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}

	if !services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("expected the grant to fire")
	}
	if services.runner.options.MaxElapsedSecond <= 451 {
		t.Fatalf("a turn granted more calls and more steps has to be given the time to spend them, got %d", services.runner.options.MaxElapsedSecond)
	}
}

func TestAGrantGivesMoreTimeEvenWhenStepsGotCheaperSinceTheBudgetWasSet(t *testing.T) {
	lowProfile := TaskLevelProfileForLevel(TaskLevelLow)
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  lowProfile.MaxToolCallCount,
		MaxIterationCount: lowProfile.MaxIterationCount,
	})
	services.runner.noteModelInUse("measured-model")
	for range 3 {
		services.runner.iterationCostObserver.Record("measured-model", 8*time.Second)
	}
	services.runner.setElapsedBudgetFromProfile(lowProfile)
	budgetSetAtIntake := services.runner.options.MaxElapsedSecond
	for range 9 {
		services.runner.iterationCostObserver.Record("measured-model", 3*time.Second)
	}
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelLow}}

	if !services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("expected the grant to fire")
	}
	grantedSeconds := services.runner.options.MaxElapsedSecond
	proportionalSeconds := budgetSetAtIntake * mediumProfile.MaxIterationCount / lowProfile.MaxIterationCount
	if grantedSeconds < proportionalSeconds {
		t.Fatalf("a grant of twice the steps has to bring the time to spend them: %d seconds at intake, %d granted, at least %d expected", budgetSetAtIntake, grantedSeconds, proportionalSeconds)
	}
}

func TestAGrantWithNoStatedCeilingKeepsTheProfileClock(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  mediumProfile.MaxToolCallCount,
		MaxIterationCount: mediumProfile.MaxIterationCount,
		MaxElapsedSecond:  451,
	})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}

	services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall)

	if services.runner.options.MaxElapsedSecond <= 451 {
		t.Fatalf("a caller that set no deadline bounds nothing, so the granted profile stands, got %d", services.runner.options.MaxElapsedSecond)
	}
}

func TestAGrantTellsTheAgentItsBudgetChanged(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	highProfile := TaskLevelProfileForLevel(TaskLevelHigh)
	granted := grantedBudgetObservation(nil, TurnOptions{
		MaxToolCallCount:  highProfile.MaxToolCallCount,
		MaxIterationCount: highProfile.MaxIterationCount,
	})

	if !strings.Contains(granted.Output.Content, strconv.Itoa(highProfile.MaxToolCallCount)) {
		t.Fatalf("the new budget is the point of the message, got %q", granted.Output.Content)
	}
	if strings.Contains(granted.Output.Content, strconv.Itoa(mediumProfile.MaxToolCallCount)) {
		t.Fatalf("quoting the old number again is what the agent already believed, got %q", granted.Output.Content)
	}
	if !strings.Contains(granted.Output.Content, "no longer applies") {
		t.Fatalf("an earlier budget check told the agent to stop exploring and has to be retired by name, got %q", granted.Output.Content)
	}
}

func mediumLevelRunner() *AgentTurnRunner {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	return &AgentTurnRunner{
		options: TurnOptions{
			TaskLevel:         TaskLevelMedium,
			MaxIterationCount: mediumProfile.MaxIterationCount,
			MaxToolCallCount:  mediumProfile.MaxToolCallCount,
			MaxElapsedSecond:  int((15 * time.Minute).Seconds()),
		},
	}
}

func TestARunWithAnUnspentLevelGrantIsNotToldToWrapUp(t *testing.T) {
	runner := mediumLevelRunner()
	state := agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	atTheWrapUpMark := (mediumProfile.MaxToolCallCount*wrapUpThresholdPercent + 99) / 100

	stage := limitPressureStageFor(1, atTheWrapUpMark, 0, runner.reachableLimits(state))

	if stage == limitPressureStageWrapUp {
		t.Fatalf("the grant fires only when the count passes the ceiling, so telling the run to stop short of it means a task guessed too small never reaches the level it needed: %d of %d calls", atTheWrapUpMark, mediumProfile.MaxToolCallCount)
	}
}

func TestARunWhoseGrantIsSpentIsToldToWrapUp(t *testing.T) {
	runner := mediumLevelRunner()
	state := agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}, GrantedTaskLevel: TaskLevelHigh}
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	atTheWrapUpMark := (mediumProfile.MaxToolCallCount*wrapUpThresholdPercent + 99) / 100

	stage := limitPressureStageFor(1, atTheWrapUpMark, 0, runner.reachableLimits(state))

	if stage != limitPressureStageWrapUp {
		t.Fatalf("with nothing left to grant, the ceiling it holds is the one it runs out against: got %q", stage)
	}
}

func TestTheStepBudgetLineQuotesTheBudgetTheRunCanReach(t *testing.T) {
	runner := mediumLevelRunner()
	state := agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}, ToolCallCount: 21}
	highProfile := TaskLevelProfileForLevel(TaskLevelHigh)

	line := runner.stepBudgetContext(state)

	if !strings.Contains(line, strconv.Itoa(highProfile.MaxToolCallCount)) {
		t.Fatalf("the runtime no longer treats this run as under pressure, and telling it five calls remain contradicts that: %s", line)
	}
}

func TestTheStepBudgetLineQuotesTheHeldBudgetOnceTheGrantIsSpent(t *testing.T) {
	runner := mediumLevelRunner()
	state := agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}, GrantedTaskLevel: TaskLevelHigh, ToolCallCount: 21}
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)

	line := runner.stepBudgetContext(state)

	if !strings.Contains(line, strconv.Itoa(mediumProfile.MaxToolCallCount)) {
		t.Fatalf("with nothing left to grant, the ceiling it holds is the one to quote: %s", line)
	}
}

func TestARefreshNeverLowersTheWallMidRun(t *testing.T) {
	runner := mediumLevelRunner()
	runner.options.MaxElapsedSecond = 900
	runner.iterationCostObserver = NewIterationCostObserver()
	runner.modelInUse = "deepseek/deepseek-v4-flash"
	for sampleIndex := 0; sampleIndex < 6; sampleIndex++ {
		runner.iterationCostObserver.Record(runner.modelInUse, time.Second)
	}

	runner.refreshElapsedBudget(TaskLevelMedium)

	if runner.options.MaxElapsedSecond < 900 {
		t.Fatalf("a median built from the cheapest steps so far shrank the wall to %ds of a 900s budget and the clock killed calls the level meant to allow", runner.options.MaxElapsedSecond)
	}
}

func TestAnElapsedWallGrantsTheSameOneLevelTheIterationWallDoes(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:  mediumProfile.MaxToolCallCount,
		MaxIterationCount: mediumProfile.MaxIterationCount,
	})
	spentTheWholeBudget := time.Now().Add(-time.Duration(services.runner.options.MaxElapsedSecond) * time.Second)
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium, EffortStartedAt: spentTheWholeBudget}}

	_, isElapsed, errorValue := services.runner.stopForElapsedLimitIfReached(context.Background(), "task-1", state.Request, state, 3)

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if isElapsed {
		t.Fatal("a slow model exhausts the clock before the step ceiling, and a wall only the step path can raise kills every run on that model")
	}
	if !state.didExtendBudgetOneLevel() {
		t.Fatal("expected the elapsed wall to spend the same single grant the iteration wall spends")
	}
	_, isElapsedAfterGrant, _ := services.runner.stopForElapsedLimitIfReached(context.Background(), "task-1", state.Request, state, 3)
	if isElapsedAfterGrant {
		t.Fatal("the granted level's clock has to cover more than the level it replaced, or the grant bought nothing")
	}
}

func countedTaskDeleteToolSet() (*toolcontract.ToolSet, *int) {
	definition := taskDeleteToolDefinition()
	toolSet := toolcontract.NewToolSet([]string{definition.Name})
	toolSet.AllowTestReplacement()
	toolCallCount := 0
	registerTestTool(toolSet, definition, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		toolCallCount++
		result := toolcontract.ToolSuccessData("deleted", json.RawMessage(`{"taskID":"task-1"}`))
		result.Effects = deletedTaskObservation().Effects
		return result, nil
	})
	return toolSet, &toolCallCount
}

func TestAGrantThatAddsNoTimeStopsAtTheElapsedLimitWithItsClosingReply(t *testing.T) {
	languageModel := newElapsedClosingLanguageModel("", "", "작업 시간이 끝나 진행 상황을 저장했습니다.")
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(languageModel, TurnOptions{
		MaxToolCallCount:    mediumProfile.MaxToolCallCount,
		MaxIterationCount:   mediumProfile.MaxIterationCount,
		MaxElapsedSecond:    3,
		DeadlineSecond:      3,
		ElapsedBudgetSource: ElapsedBudgetFromLevel,
	})
	toolSet := newTestCapabilityToolSet([]string{"task_add"})

	result, errorValue := services.runner.RunTurn(context.Background(), AgentTurnRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID:        "conversation-1",
		Prompt:                "분기 결산 운영 검토 업무를 등록해줘",
		ResponseLanguage:      ResponseLanguageKorean,
		TaskLevel:             TaskLevelMedium,
		ToolSet:               toolSet,
		PinnedToolNames:       toolSet.ListToolNames(),
		RequiredEvidenceTools: []string{"task_add"},
		EffortStartedAt:       time.Now().Add(-2500 * time.Millisecond),
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if result.TaskRun.Status != agentcontract.TaskStatusBlocked || result.TaskRun.FailureReason != "max_elapsed" {
		t.Fatalf("a grant capped by the caller's deadline buys no time, so the run has to stop at its elapsed limit; got %+v", result.TaskRun)
	}
	if taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), agentcontract.TaskEventAgentTurnAbandoned, "") {
		t.Fatal("the run was abandoned as if the agent never acted, so its notice is written without the work it did")
	}
	if taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), agentcontract.TaskEventAgentBudgetExtendedOneLevel, "") {
		t.Fatal("a grant that adds no time was recorded as an extension, and the agent was told its budget grew")
	}
	assertSingleElapsedClosing(t, languageModel)
}

func TestARunOutWorkClockIsTheElapsedLimitAndACancelledTaskIsNot(t *testing.T) {
	expiredWork, cancelWork := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelWork()
	cancelledTask, cancelTask := context.WithCancel(context.Background())
	cancelTask()

	if !workClockRanOut(expiredWork, context.Background()) {
		t.Fatal("a work clock past its deadline under a live task is the elapsed limit")
	}
	if workClockRanOut(expiredWork, cancelledTask) {
		t.Fatal("a task its caller cancelled has an owner who records the outcome; it is not the elapsed limit")
	}
}

func TestAGrantTheCallersDeadlineCapsDoesNotAnswerTheClockWall(t *testing.T) {
	mediumProfile := TaskLevelProfileForLevel(TaskLevelMedium)
	services := newTurnRunnerTestServices(nil, TurnOptions{
		MaxToolCallCount:    mediumProfile.MaxToolCallCount,
		MaxIterationCount:   mediumProfile.MaxIterationCount,
		MaxElapsedSecond:    300,
		DeadlineSecond:      300,
		ElapsedBudgetSource: ElapsedBudgetFromLevel,
	})
	state := &agentTaskState{Request: AgentTurnRequest{TaskLevel: TaskLevelMedium}}

	if services.runner.extendBudgetOneLevelOnce("task-1", state, clockWall) {
		t.Fatal("a grant capped at the deadline the clock already stands on buys no time, so it cannot answer the clock")
	}
	if state.didExtendBudgetOneLevel() || taskEventsContain(services.taskEventService.ListTaskEvent("task-1"), agentcontract.TaskEventAgentBudgetExtendedOneLevel, "") {
		t.Fatal("a refused grant has to stay unspent and unrecorded, or the steps wall later finds it gone")
	}
	if !services.runner.extendBudgetOneLevelOnce("task-1", state, stepWall) {
		t.Fatal("the same grant still raises the step wall")
	}
	if services.runner.options.MaxElapsedSecond != 300 {
		t.Fatalf("the clock stays at the deadline, got %d", services.runner.options.MaxElapsedSecond)
	}
}
