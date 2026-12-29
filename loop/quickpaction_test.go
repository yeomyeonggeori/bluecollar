package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestQuickpactionStubsOldestToolResultsUntilTargetAndIsIdempotent(t *testing.T) {
	options := TurnOptions{ContextWindowTokens: 100000}
	provider := &nativeAgentActionLanguageModel{}
	services := newTurnRunnerTestServices(provider, options)
	observations := numberedContextSummaryObservations(20, 20000, "verbose-output")
	observations[1].Effects = []toolcontract.ResourceEffect{{ObjectType: "file", Effect: "changed", Path: "main.go"}}

	state := agentTaskState{
		Request:      AgentTurnRequest{Prompt: "inspect codebase"},
		Options:      options,
		Observations: observations,
	}
	firstPass := services.runner.promptStateForAction(context.Background(), "run-qp-1", state)

	if provider.chatCalls != 0 || provider.structuredCalls != 0 {
		t.Fatalf("expected zero model calls during quickpaction stubbing, got chat=%d structured=%d", provider.chatCalls, provider.structuredCalls)
	}
	if len(firstPass.Observations) != len(observations) {
		t.Fatalf("expected Stage 1 stubbing to keep every tool call entry, got %d of %d", len(firstPass.Observations), len(observations))
	}
	if !strings.HasPrefix(firstPass.Observations[0].ContentText(), quickpactionStubPrefix) {
		t.Fatalf("expected oldest unpinned result to be stubbed, got %q", firstPass.Observations[0].ContentText())
	}
	if firstPass.Observations[1].ContentText() != observations[1].ContentText() {
		t.Fatal("expected pinned state-changing observation to stay verbatim")
	}
	for index := len(observations) - quickpactionPreserveRecentCount; index < len(observations); index++ {
		if firstPass.Observations[index].ContentText() != observations[index].ContentText() {
			t.Fatalf("expected recent observation %d to stay verbatim", index)
		}
	}
	afterTokens := services.runner.estimateActionPromptTokenCount(firstPass)
	if afterTokens > compactionTriggerTokenThreshold(options.ContextWindowTokens) {
		t.Fatalf("expected stubbed prompt under trigger threshold, got %d", afterTokens)
	}

	allStubbed, tokensAfterAll, _ := quickpactOldestToolResults(firstPass.Observations, map[string]bool{"obs-002": true}, afterTokens, 0)
	if allStubbed[0].ContentText() != firstPass.Observations[0].ContentText() {
		t.Fatal("expected already-stubbed oldest result to stay unchanged on a second pass")
	}
	secondPass, _, stubbedAgain := quickpactOldestToolResults(allStubbed, map[string]bool{"obs-002": true}, tokensAfterAll, 0)
	if len(stubbedAgain) != 0 || secondPass[0].ContentText() != allStubbed[0].ContentText() {
		t.Fatalf("expected stubbing to be idempotent once all eligible results are stubbed, stubbedAgain=%v", stubbedAgain)
	}
}

func TestQuickpactionStripsOldToolCallsWhenHugeInputsExceedBudget(t *testing.T) {
	options := TurnOptions{ContextWindowTokens: 100000}
	provider := &nativeAgentActionLanguageModel{}
	services := newTurnRunnerTestServices(provider, options)
	observations := make([]turnObservation, 0, 16)
	for index := 1; index <= 16; index++ {
		observations = append(observations, turnObservation{
			ToolCallResult: agentcontract.ToolCallResult{
				ObservationID: nextObservationID(index),
				ToolInput:     json.RawMessage(`{"path":"file.txt","content":"` + strings.Repeat("a", 24000) + `"}`),
			},
			Action:        "continue",
			Tool:          toolcontract.WriteToolName,
			AssistantText: "writing chunk " + nextObservationID(index),
			Output:        toolcontract.ToolOutput{Content: "saved"},
		})
	}

	state := agentTaskState{
		Request:      AgentTurnRequest{Prompt: "generate large output"},
		Options:      options,
		Observations: observations,
	}
	compacted := services.runner.promptStateForAction(context.Background(), "run-qp-2", state)

	if provider.chatCalls != 0 || provider.structuredCalls != 0 {
		t.Fatalf("expected Stage 2 stripping without model calls, got chat=%d structured=%d", provider.chatCalls, provider.structuredCalls)
	}
	if compacted.Observations[0].Tool != "" || compacted.Observations[0].AssistantText != "writing chunk obs-001" {
		t.Fatalf("expected oldest stripped tool call to keep assistant text only, got tool=%q assistant=%q", compacted.Observations[0].Tool, compacted.Observations[0].AssistantText)
	}
	last := compacted.Observations[len(compacted.Observations)-1]
	if last.ObservationID != "obs-016" || last.Tool != toolcontract.WriteToolName {
		t.Fatalf("expected newest tool call preserved verbatim, got %+v", last)
	}
	afterTokens := services.runner.estimateActionPromptTokenCount(compacted)
	if afterTokens > compactionTriggerTokenThreshold(options.ContextWindowTokens) {
		t.Fatalf("expected Stage 2 stripping to fit under trigger threshold, got %d", afterTokens)
	}
}

func TestQuickpactionPrecedesDecisionModelWhenToolStubbingIsEnough(t *testing.T) {
	provider := &contextSummaryLanguageModel{content: completeSummaryResponseForTest(`{"goal":"inspect"}`)}
	services := newContextCompactionTestServices(provider, TurnOptions{ContextWindowTokens: 100000})
	decisionModel := services.runner.decisionModel.(*contextSelectionDecisionModel)
	observations := numberedContextSummaryObservations(24, 18000, "tool-only-record")
	state := agentTaskState{
		Request:      AgentTurnRequest{Prompt: "inspect the collection"},
		Options:      services.runner.options,
		Observations: observations,
	}

	compacted := services.runner.promptStateForAction(t.Context(), "run-qp-decision-model", state)

	if len(provider.requests) != 0 || len(decisionModel.requests) != 0 {
		t.Fatalf("expected quickpaction to avoid summary and decision calls, got summary=%d decision=%d", len(provider.requests), len(decisionModel.requests))
	}
	if !strings.HasPrefix(compacted.Observations[0].ContentText(), quickpactionStubPrefix) {
		t.Fatalf("expected oldest tool result to be stubbed, got %q", compacted.Observations[0].ContentText())
	}
	if services.runner.estimateActionPromptTokenCount(compacted) > compactionTriggerTokenThreshold(state.Options.ContextWindowTokens) {
		t.Fatal("expected quickpaction result under trigger threshold")
	}
}

func TestStepBudgetContextIncludesRuntimeMeter(t *testing.T) {
	runner := mediumLevelRunner()
	runner.options.ContextWindowTokens = 200000
	runner.options.MaxElapsedSecond = 300

	emptyState := agentTaskState{
		Request: AgentTurnRequest{TaskLevel: TaskLevelMedium},
		Options: runner.options,
	}
	stepZero := runner.stepBudgetContextWithMeter(emptyState, 0)
	if strings.Contains(stepZero, "Meter:") {
		t.Fatalf("expected no meter line on step zero with zero elapsed, got:\n%s", stepZero)
	}

	activeState := agentTaskState{
		Request:      AgentTurnRequest{TaskLevel: TaskLevelMedium},
		Options:      runner.options,
		Observations: numberedContextSummaryObservations(4, 16000, "sample"),
	}
	activeBudget := runner.stepBudgetContextWithMeter(activeState, 42*time.Second)
	if !strings.Contains(activeBudget, "Meter:") || !strings.Contains(activeBudget, "context ~") || !strings.Contains(activeBudget, "elapsed 42s/") {
		t.Fatalf("expected runtime meter with context and elapsed, got:\n%s", activeBudget)
	}
}

func TestQuickpactionKeepsItsCutUntilTheBudgetIsReachedAgain(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	observations := numberedContextSummaryObservations(40, 20000, "verbose-output")
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect codebase"}, Options: services.runner.options}

	previous := []turnObservation{}
	cuts := 0
	for step := 1; step <= len(observations); step++ {
		state.Observations = observations[:step]
		shown := services.runner.promptStateForAction(t.Context(), "run-qp-stable", state).Observations
		if len(shown) != step {
			t.Fatalf("expected step %d to keep every call, got %d", step, len(shown))
		}
		for index := range previous {
			if previous[index].ContentText() != shown[index].ContentText() {
				cuts++
				break
			}
		}
		previous = shown
	}
	if cuts == 0 || cuts > 6 {
		t.Fatalf("expected the shown history to change only when the budget is reached again, got %d changes in %d steps", cuts, len(observations))
	}
}
