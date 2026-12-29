package loop

import (
	"context"
	"encoding/json"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestNativeToolResultsTriggerExistingContextPruning(t *testing.T) {
	options := TurnOptions{ContextWindowTokens: 100000}
	provider := &nativeAgentActionLanguageModel{}
	services := newTurnRunnerTestServices(provider, options)
	observations := numberedContextSummaryObservations(24, 18000, "catalog-row")
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect the collection"}, Options: options, Observations: observations}
	visible := services.runner.promptStateForAction(context.Background(), "run-1", state).Observations
	if len(visible) != len(observations) {
		t.Fatalf("expected the same observation IDs, got %d of %d", len(visible), len(observations))
	}
	if !strings.HasPrefix(visible[0].ContentText(), quickpactionNotePrefix) {
		t.Fatal("native raw tool results exceeded the context budget but only their short summaries were counted")
	}
	if visible[len(visible)-1].ContentText() != observations[len(observations)-1].ContentText() {
		t.Fatal("the newest result was changed before the model could act on it")
	}
	if len(observations[0].ContentText()) < 18000 {
		t.Fatal("prompt pruning changed the original observation")
	}
	if provider.chatCalls != 0 || provider.structuredCalls != 0 {
		t.Fatal("existing deterministic pruning added a model call")
	}
	before := nativeAgentActionRequestFor(t, state)
	after := nativeAgentActionRequestFor(t, withPromptObservations(state, visible))
	encodedBefore, errorValue := json.Marshal(before)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	encodedAfter, errorValue := json.Marshal(after)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	t.Logf("serialized request bytes: before=%d after=%d; estimated tokens: before=%d after=%d", len(encodedBefore), len(encodedAfter), estimateChatCompletionTokenCount(before), estimateChatCompletionTokenCount(after))
}

func TestNativeContextPruningPreservesActiveFailureEvidence(t *testing.T) {
	options := TurnOptions{ContextWindowTokens: 100000}
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, options)
	observations := numberedContextSummaryObservations(24, 18000, "catalog-row")
	for index := range observations {
		observations[index].ToolIsReadOnly = true
	}
	observations[21].Failure = &toolcontract.ToolFailure{Kind: toolcontract.FailureExternalService, Code: toolcontract.FailureCodes.OperationFailed.String(), UserSafeSummary: "upstream service unavailable"}
	observations[21].ToolInputKey = "bash\x00{\"command\":\"read collection\"}"
	if _, hasFailureDebt := activeFailureDebt(observations); !hasFailureDebt {
		t.Fatal("the fixture does not represent an unresolved tool failure")
	}
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect the collection"}, Options: options, Observations: observations}
	visible := services.runner.promptStateForAction(context.Background(), "run-1", state).Observations
	if !strings.HasPrefix(visible[0].ContentText(), quickpactionNotePrefix) {
		t.Fatal("older unpinned results were not pruned")
	}
	for index := 21; index < len(observations); index++ {
		if visible[index].ContentText() != observations[index].ContentText() || visible[index].Failure != observations[index].Failure {
			t.Fatal("active failure evidence or its recovery observations were changed")
		}
	}
}

func TestNativeContextBudgetIncludesToolCallArguments(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{})
	state := nativeAgentActionTestState()
	state.Observations = []turnObservation{{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001", ToolInput: json.RawMessage(`{"path":"output.txt","content":"` + strings.Repeat("x", 30000) + `"}`)}, Action: "continue", Tool: "write", Output: toolcontract.ToolOutput{Content: "saved"}}}
	if services.runner.estimateActionPromptTokenCount(state) < 7500 {
		t.Fatal("the source text in a prior write call was omitted from its request budget")
	}
}

func TestNativeRequestsWithinBudgetKeepTheirToolResults(t *testing.T) {
	options := TurnOptions{ContextWindowTokens: 100000}
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, options)
	observations := numberedContextSummaryObservations(12, 1000, "catalog-row")
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect the collection"}, Options: options, Observations: observations}
	visible := services.runner.promptStateForAction(context.Background(), "run-1", state).Observations
	if len(visible) != len(observations) {
		t.Fatal("a request within budget lost observations")
	}
	for index, observation := range observations {
		if visible[index].ContentText() != observation.ContentText() || visible[index].ObservationID != observation.ObservationID {
			t.Fatal("a request within budget changed tool result content or identity")
		}
	}
}

func TestAScreenshotDoesNotCompactARequestThatFits(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{})
	state := nativeAgentActionTestState()
	state.Observations = numberedContextSummaryObservations(10, 1000, "menu-row")
	screenshot := observationCarryingAnImage("obs-screenshot")
	screenshot.Attachments[0].ContentBase64 = strings.Repeat("A", 1_600_000)
	state.Observations = append(state.Observations, screenshot)

	visible := services.runner.promptStateForAction(context.Background(), "run-1", state).Observations

	if len(visible) != len(state.Observations) || visible[0].ContentText() != state.Observations[0].ContentText() {
		t.Fatalf("one screenshot cost the model the calls before it: %d of %d observations left, the first reading %q", len(visible), len(state.Observations), visible[0].ContentText())
	}
}

func TestScreenshotsThatFillTheBudgetAreStillCounted(t *testing.T) {
	screenshot := model.MessagePart{Type: "image", MimeType: "image/png", DataBase64: strings.Repeat("A", 1_600_000)}
	parts := []model.MessagePart{}
	for range maxProgressObservations {
		parts = append(parts, screenshot)
	}

	estimated := estimatePromptTokenCount([]model.Message{{Role: "user", Parts: parts}})

	if estimated < maxProgressObservations*maximumTokensPerImage {
		t.Fatalf("twelve screenshots were budgeted at %d tokens", estimated)
	}
}

func BenchmarkActionContextBudget(b *testing.B) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{})
	state := nativeAgentActionTestState()
	state.Observations = numberedContextSummaryObservations(24, 18000, "catalog-row")
	b.Run("actual-native-request-estimate", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			services.runner.estimateActionPromptTokenCount(state)
		}
	})
}
