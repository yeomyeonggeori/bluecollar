package loop

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestTaskContextCompactionTriggersOnlyOverBudget(t *testing.T) {
	observations := numberedConversationSummaryObservations(12, 2000, "history")
	summaryResponse := `{"goal":"ship","completedSteps":["rolled summary"],"artifacts":[],"keyDecisions":[],"exhaustedRecoveryRoutes":[],"activeFailureDebt":[],"nextPlan":["finish"]}`
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(summaryResponse), finishMessageDocument("done")}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})

	_, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations})

	if errorValue != nil {
		t.Fatalf("expected over-budget action to succeed: %v", errorValue)
	}
	if len(languageModel.requests) != 2 {
		t.Fatalf("expected summary and action requests, got %d", len(languageModel.requests))
	}
	if languageModel.requests[0].StructuredOutputSchema.Name != "bluecollar_task_context_summary" {
		t.Fatalf("expected first request to compact context, got %s", languageModel.requests[0].StructuredOutputSchema.Name)
	}

	underBudgetModel := &sequenceLanguageModel{contents: []string{finishMessageDocument("done")}}
	underBudgetServices := newContextCompactionTestServices(underBudgetModel, TurnOptions{ContextWindowTokens: 1000000})

	_, errorValue = underBudgetServices.runner.nextAction(context.Background(), "task-2", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations})

	if errorValue != nil {
		t.Fatalf("expected under-budget action to succeed: %v", errorValue)
	}
	if len(underBudgetModel.requests) != 1 {
		t.Fatalf("expected only action request under budget, got %d", len(underBudgetModel.requests))
	}
	if underBudgetModel.requests[0].StructuredOutputSchema.Name == "bluecollar_task_context_summary" {
		t.Fatal("did not expect summary request under budget")
	}
}

func TestTaskContextCompactionReplacesOldPromptObservationsOnly(t *testing.T) {
	observations := numberedContextSummaryObservations(12, 2000, "OLD_MARKER")
	for index := range observations {
		observations[index].AssistantText = "checking " + observations[index].Summary
	}
	summaryResponse := `{"goal":"ship","completedSteps":["rolled summary"],"artifacts":["/workspace/report/index.html"],"keyDecisions":[],"exhaustedRecoveryRoutes":[],"activeFailureDebt":[],"nextPlan":["finish"]}`
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(summaryResponse), finishMessageDocument("done")}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})

	_, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations})

	if errorValue != nil {
		t.Fatalf("expected action to succeed: %v", errorValue)
	}
	actionPrompt := structuredRequestText(languageModel.requests[1])
	if strings.Contains(actionPrompt, "OLD_MARKER-001") {
		t.Fatalf("expected compacted observation to be removed from action prompt")
	}
	if !strings.Contains(actionPrompt, "rolled summary") {
		t.Fatalf("expected synthetic summary in action prompt, got %s", actionPrompt)
	}
	if !taskEventsContain(services.taskEventService.ListTaskEvent("task-1"), agentcontract.TaskEventAgentContextSummary, "rolled summary") {
		t.Fatalf("expected context summary event to be persisted")
	}
	if !strings.Contains(observations[0].ContentText(), "OLD_MARKER-001") {
		t.Fatalf("expected canonical observations to stay intact, got %+v", observations[0])
	}
}

func TestTaskContextCompactionPinsActiveFailureDebt(t *testing.T) {
	observations := numberedConversationSummaryObservations(5, 2000, "OLD_MARKER")
	failureObservation := newFailureObservation("obs-006", "continue", "bash", "ACTIVE_FAILURE_MARKER", toolcontract.FailureUnknown, toolcontract.FailureCodes.OperationFailed, "bash")
	failureObservation.ToolInputKey = "bash\x00failed"
	observations = append(observations, failureObservation)
	for index := 7; index <= 18; index++ {
		observation := newContentObservation(nextObservationID(index), "recovery_guidance", "", strings.Repeat("recovery ", 250))
		observation.Summary = observation.ContentText()
		observations = append(observations, observation)
	}
	summaryResponse := `{"goal":"recover","completedSteps":["old work"],"artifacts":[],"keyDecisions":[],"exhaustedRecoveryRoutes":[],"activeFailureDebt":["ACTIVE_FAILURE_MARKER"],"nextPlan":["recover"]}`
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(summaryResponse), finishMessageDocument("done")}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})

	_, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "recover"}, agentTaskState{Observations: observations})

	if errorValue != nil {
		t.Fatalf("expected action to succeed: %v", errorValue)
	}
	actionPrompt := structuredRequestText(languageModel.requests[1])
	if !strings.Contains(actionPrompt, "ACTIVE_FAILURE_MARKER") {
		t.Fatalf("expected active failure debt to remain verbatim, got %s", actionPrompt)
	}
	if strings.Contains(actionPrompt, "OLD_MARKER-001") {
		t.Fatalf("expected older non-pinned observation to be compacted")
	}
}

func TestTaskContextSummaryTruncationIsNonFatal(t *testing.T) {
	observations := numberedConversationSummaryObservations(12, 2000, "OLD_MARKER")
	for index := range observations {
		observations[index].Action = "assistant_message"
	}
	languageModel := &truncatingSummaryLanguageModel{}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})

	_, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations})

	if errorValue != nil {
		t.Fatalf("expected summary truncation to be non-fatal: %v", errorValue)
	}
	if len(languageModel.requests) != 2 {
		t.Fatalf("expected failed summary plus action request, got %d", len(languageModel.requests))
	}
	actionPrompt := structuredRequestText(languageModel.requests[1])
	if !strings.Contains(actionPrompt, "OLD_MARKER-001") {
		t.Fatalf("expected un-compacted observations to be preserved after truncation, got %s", actionPrompt)
	}
}

func numberedContextSummaryObservations(count int, contentSize int, markerPrefix string) []turnObservation {
	observations := []turnObservation{}
	for index := 1; index <= count; index++ {
		marker := markerPrefix + "-" + strings.TrimPrefix(nextObservationID(index), "obs-")
		observation := newContentObservation(nextObservationID(index), "continue", "bash", marker+" "+strings.Repeat("x", contentSize))
		observation.Summary = marker
		observations = append(observations, observation)
	}
	return observations
}

func structuredRequestText(request model.StructuredResponseRequest) string {
	parts := []string{request.StructuredOutputSchema.Name}
	for _, message := range request.Messages {
		parts = append(parts, message.Role, message.Content)
		for _, part := range message.Parts {
			parts = append(parts, part.Text, part.DataBase64)
		}
	}
	return strings.Join(parts, "\n")
}

type truncatingSummaryLanguageModel struct {
	requests []model.StructuredResponseRequest
}

func (languageModel *truncatingSummaryLanguageModel) GenerateResponse(context.Context, string) (string, error) {
	return "", nil
}

func (languageModel *truncatingSummaryLanguageModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	languageModel.requests = append(languageModel.requests, request)
	if request.StructuredOutputSchema.Name == "bluecollar_task_context_summary" {
		return model.StructuredResponse{}, errors.New("structured output truncated: finish reason length")
	}
	return model.StructuredResponse{Content: finishMessageDocument("done")}, nil
}

func TestASummaryLongerThanWhatItReplacesIsDiscardedAndNotRetried(t *testing.T) {
	observations := numberedConversationSummaryObservations(40, 12, "SHORT_MARKER")
	completedSteps := []string{}
	for index := 0; index < 24; index++ {
		completedSteps = append(completedSteps, `"`+strconv.Itoa(index)+" "+strings.Repeat("step ", 90)+`"`)
	}
	longSummary := `{"goal":"ship","completedSteps":[` + strings.Join(completedSteps, ",") + `],"artifacts":[],"keyDecisions":[],"exhaustedRecoveryRoutes":[],"activeFailureDebt":[],"nextPlan":[]}`
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(longSummary), finishMessageDocument("done"), finishMessageDocument("done")}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})

	if _, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations}); errorValue != nil {
		t.Fatalf("expected action to succeed: %v", errorValue)
	}

	taskEvents := services.taskEventService.ListTaskEvent("task-1")
	if taskEventsContain(taskEvents, agentcontract.TaskEventAgentContextSummary, "step step") {
		t.Fatal("a summary bigger than the observations it replaces is not compaction; recording it grows the prompt and calls the work done")
	}
	if !taskEventsContain(taskEvents, agentcontract.TaskEventAgentContextCompactionFreedNothing, "estimatedTokensBefore") {
		t.Fatalf("a discarded pass has to say so, or the next reader sees a task that never tried: %d events", len(taskEvents))
	}

	if _, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship"}, agentTaskState{Observations: observations}); errorValue != nil {
		t.Fatalf("expected the second action to succeed: %v", errorValue)
	}
	summaryRequestCount := 0
	for _, request := range languageModel.requests {
		if request.StructuredOutputSchema.Name == "bluecollar_task_context_summary" {
			summaryRequestCount++
		}
	}
	if summaryRequestCount != 1 {
		t.Fatalf("summarizing the same observations again buys the same nothing and is paid for again: %d summary calls", summaryRequestCount)
	}
}

func TestCompactedStepsAreSavedWhereTheAgentCanReadThemBack(t *testing.T) {
	observations := numberedContextSummaryObservations(12, 2000, "OLD_MARKER")
	summaryResponse := `{"goal":"ship","completedSteps":["rolled summary"],"artifacts":[],"keyDecisions":[],"exhaustedRecoveryRoutes":[],"activeFailureDebt":[],"nextPlan":["finish"]}`
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(summaryResponse), finishMessageDocument("done")}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})
	store := &recordingSpillStore{locator: "/workspace/private/people/p1/tmp/tasks/task-1/spill/compacted-steps.jsonl", bytes: 24000, hint: "Use grep or sed on that path."}
	services.runner.UseToolResultSpillStore(store)

	if _, errorValue := services.runner.nextAction(context.Background(), "task-1", AgentTurnRequest{Prompt: "ship", WorkspaceRootPath: "/workspace"}, agentTaskState{Observations: observations}); errorValue != nil {
		t.Fatalf("expected action to succeed: %v", errorValue)
	}

	if len(store.saved) != 1 || !strings.Contains(store.saved[0].Content, "OLD_MARKER-001") {
		t.Fatalf("a summary keeps what the summarizer chose; the steps it replaced have to be kept whole somewhere, got %d saves", len(store.saved))
	}
	if !strings.Contains(structuredRequestText(languageModel.requests[1]), store.locator) {
		t.Fatal("the agent cannot go back to a compacted step it was never told was saved")
	}
}
