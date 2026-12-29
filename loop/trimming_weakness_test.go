package loop

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestARestartAfterASummaryDoesNotReviveAnsweredCalls(t *testing.T) {
	observations := numberedContextSummaryObservations(14, 2000, "history")
	languageModel := &sequenceLanguageModel{contents: []string{completeSummaryResponseForTest(`{"goal":"ship"}`)}}
	services := newContextCompactionTestServices(languageModel, TurnOptions{ContextWindowTokens: 1000})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "ship")
	for _, observation := range observations {
		services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, "tool.bash.requested", marshalEventBody(agentcontract.ToolCallRequested{ObservationID: observation.ObservationID, ToolName: "bash", Input: json.RawMessage(`{}`)}))
		services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, "tool.bash.result", marshalEventBody(observation))
	}
	request := AgentTurnRequest{Prompt: "ship"}
	services.runner.promptStateForAction(t.Context(), taskRun.TaskRunID, agentTaskState{Request: request, Options: services.runner.options, Observations: observations})

	restored, errorValue := restoreAgentTaskState(request, services.runner.options, taskRun, services.taskRunService.ListTaskEvent(taskRun.TaskRunID))

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !restored.ContextSummary.accountsForTaskEvents() {
		t.Fatal("the fixture did not write a checkpoint")
	}
	seen := map[string]bool{}
	for _, observation := range restored.Observations {
		if observation.Failed() || seen[observation.ObservationID] {
			t.Fatalf("an answered call came back as interrupted or twice: %s", observation.ObservationID)
		}
		seen[observation.ObservationID] = true
	}
}

func TestACleanRestartIsNotTrimmedByTheAttemptBeforeIt(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "ship")
	for _, observation := range numberedContextSummaryObservations(6, 2000, "before") {
		services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, "tool.bash.result", marshalEventBody(observation))
	}
	services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentToolResultsPruned, marshalEventBody(toolResultPruning{StubbedObservationIDs: []string{"obs-002", "obs-003"}, StrippedObservationIDs: []string{"obs-001"}}))
	services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentNoProgressLoopPaused, "{}")
	services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentSteerReceived, "{}")

	restored, errorValue := restoreAgentTaskState(AgentTurnRequest{Prompt: "ship"}, services.runner.options, taskRun, services.taskRunService.ListTaskEvent(taskRun.TaskRunID))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	fresh := numberedContextSummaryObservations(3, 2000, "after")[1:]
	restored.Observations = append(restored.Observations, fresh...)
	shown := services.runner.promptStateForAction(t.Context(), taskRun.TaskRunID, restored).Observations

	if len(shown) != 3 || shown[0].ContentText() != restored.Observations[0].ContentText() || shown[1].ContentText() != fresh[0].ContentText() || shown[2].ContentText() != fresh[1].ContentText() {
		t.Fatalf("results of the new attempt were hidden by the old one: %d shown", len(shown))
	}
}

func TestTheSummaryStageKeepsWhatQuickpactionFreed(t *testing.T) {
	provider := &contextSummaryLanguageModel{content: completeSummaryResponseForTest(`{"goal":"inspect"}`)}
	services := newContextCompactionTestServices(provider, TurnOptions{ContextWindowTokens: 100000})
	services.runner.decisionModel.(*contextSelectionDecisionModel).defaultChoice = "true"
	observations := numberedContextSummaryObservations(20, 14000, "row")
	last := newContentObservation("obs-021", "continue", "bash", strings.Repeat("p", 4*62000))
	observations = append(observations, last)
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect"}, Options: services.runner.options, Observations: observations}

	shown := services.runner.promptStateForAction(t.Context(), "fallthrough", state)

	if tokens := services.runner.estimateActionPromptTokenCount(shown); tokens > 80000 {
		t.Fatalf("the space quickpaction freed was given back: %d tokens", tokens)
	}
}

func TestASummaryIsNotWrittenAgainForOneMoreStep(t *testing.T) {
	provider := &contextSummaryLanguageModel{content: completeSummaryResponseForTest(`{"goal":"` + strings.Repeat("long ", 9000) + `"}`)}
	services := newContextCompactionTestServices(provider, TurnOptions{ContextWindowTokens: 1000})
	observations := numberedConversationSummaryObservations(15, 2000, "history")
	state := agentTaskState{Request: AgentTurnRequest{Prompt: "inspect"}, Options: services.runner.options, Observations: observations[:14]}
	services.runner.promptStateForAction(t.Context(), "cooldown", state)
	first := len(provider.requests)
	state.Observations = observations
	services.runner.promptStateForAction(t.Context(), "cooldown", state)

	if first != 1 || len(provider.requests) != 1 {
		t.Fatalf("one more step asked for another summary: first=%d total=%d", first, len(provider.requests))
	}
}

func TestOldWritesThatRecordedTheirEffectCanBeTrimmed(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	observations := []turnObservation{}
	for index := 1; index <= 16; index++ {
		observations = append(observations, turnObservation{
			ToolCallResult: agentcontract.ToolCallResult{ObservationID: nextObservationID(index), ToolInput: json.RawMessage(`{"content":"` + strings.Repeat("a", 24000) + `"}`), Effects: []toolcontract.ResourceEffect{{ObjectType: "file", Effect: "changed", Path: "file-" + nextObservationID(index)}}},
			Action:         "continue", Tool: toolcontract.WriteToolName, AssistantText: "writing", Output: toolcontract.ToolOutput{Content: "saved"},
		})
	}
	shown := services.runner.promptStateForAction(t.Context(), "effects", agentTaskState{Request: AgentTurnRequest{Prompt: "write"}, Options: services.runner.options, Observations: observations})

	if tokens := services.runner.estimateActionPromptTokenCount(shown); tokens > compactionTriggerTokenThreshold(100000) {
		t.Fatalf("writes could not be trimmed: %d tokens", tokens)
	}
	if !strings.Contains(recordedEffectsContext(shown.Observations), "file-obs-001") {
		t.Fatal("the record of what was changed was lost")
	}
}

func TestEveryFailureOfTheOpenEpisodeIsPinned(t *testing.T) {
	observations := numberedContextSummaryObservations(7, 100, "row")
	for _, index := range []int{4, 6} {
		observations[index].Failure = &toolcontract.ToolFailure{Kind: toolcontract.FailureUnknown, Code: toolcontract.FailureCodes.OperationFailed.String()}
		observations[index].ToolInputKey = "bash\x00{}"
	}
	observations[5].ToolIsReadOnly = true
	if _, start, open := failureDebtWithEpisodeStart(observations); !open || start != 4 {
		t.Fatalf("the fixture is not one open episode: start=%d open=%v", start, open)
	}
	if !pinnedPromptObservationIDs(observations)["obs-005"] {
		t.Fatal("the first failure of the open episode can be trimmed")
	}
}

func TestALargeFixedPromptDoesNotMoveTheCutEveryStep(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	observations := numberedContextSummaryObservations(20, 24000, "row")
	state := agentTaskState{Request: AgentTurnRequest{Prompt: strings.Repeat("brief ", 4*45000/6)}, Options: services.runner.options}
	previous, cuts := []turnObservation{}, 0
	for step := 1; step <= len(observations); step++ {
		state.Observations = observations[:step]
		shown := services.runner.promptStateForAction(t.Context(), "floor", state).Observations
		if !strings.HasPrefix(marshalEventBody(shown), strings.TrimSuffix(marshalEventBody(previous), "]")) {
			cuts++
		}
		previous = shown
	}
	if cuts > 7 {
		t.Fatalf("the cut moved %d times in %d steps", cuts, len(observations))
	}
}

func TestStrippingDoesNotBringBackImagesThatHadLeft(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "look")
	observations := []turnObservation{}
	for index := 1; index <= 13; index++ {
		observations = append(observations, observationCarryingAnImage(nextObservationID(index)))
	}
	leftCount := len(observations) - len(observationsShowingTheirImages(observations, 100000))
	pruning := toolResultPruning{StrippedObservationIDs: []string{"obs-008", "obs-009", "obs-010", "obs-011"}}
	services.taskEventService.AppendTaskEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentToolResultsPruned, marshalEventBody(pruning))

	shown := services.runner.promptStateForAction(t.Context(), taskRun.TaskRunID, agentTaskState{Request: AgentTurnRequest{Prompt: "look"}, Options: services.runner.options, Observations: observations}).Observations

	if leftCount == 0 || countImageAttachments(shown[leftCount-1]) != 0 || countImageAttachments(shown[len(shown)-1]) != 1 {
		t.Fatalf("an image that had left the prompt came back, or the newest one is missing: %d had left", leftCount)
	}
}

func TestATrimmedResultStillSaysWhereItWasSaved(t *testing.T) {
	observation := newContentObservation("obs-001", "continue", "bash", strings.Repeat("x", 5000))
	observation.SavedOutput = "/work/.results/obs-001.txt"
	stubbed, _ := quickpactedObservation(observation)
	if !strings.Contains(stubbed.ContentText(), "/work/.results/obs-001.txt") {
		t.Fatalf("the saved file is no longer reachable: %s", stubbed.ContentText())
	}
}

func TestStrippingPassesOverResultsAnotherStepNeeds(t *testing.T) {
	observations := numberedContextSummaryObservations(14, 4000, "row")
	observations[13].RelatedResultIDs = []string{"obs-001", "obs-002", "obs-003"}
	if stripped := toolCallsToStrip(observations, 10000, 7000); len(stripped) == 0 {
		t.Fatal("results needed later were counted as freed, so nothing was stripped")
	}
}

func TestARefusalIsNotTrimmedAsACallThatRan(t *testing.T) {
	observations := numberedContextSummaryObservations(6, 4000, "row")
	observations[0].Action = "policy"
	shown, _, _ := quickpactOldestToolResults(observations, map[string]bool{}, 10000, 100)
	if shown[0].ContentText() != observations[0].ContentText() {
		t.Fatalf("a refusal now reads as a call that ran: %s", shown[0].ContentText())
	}
}

func TestOnlyTheActionPromptCountsAsContextInUse(t *testing.T) {
	services := newTurnRunnerTestServices(&nativeAgentActionLanguageModel{}, TurnOptions{ContextWindowTokens: 100000})
	taskRun := services.taskRunService.CreateTaskRun("person-1", "conversation-1", "ship")
	observe := services.runner.llmCallObserverForTaskRun(taskRun.TaskRunID)
	observe(llmCallRecord{SchemaName: agentActionSchemaName, PromptTokens: 95000})
	observe(llmCallRecord{SchemaName: contextSelectionSchemaName, PromptTokens: 2000})
	if services.runner.promptTokensInUse != 95000 {
		t.Fatalf("a side call replaced the size of the conversation: %d", services.runner.promptTokensInUse)
	}
}

func TestTheNewestMessageIsNotCountedAsCompactable(t *testing.T) {
	state := agentTaskState{Request: AgentTurnRequest{VisibleContext: agentcontract.VisibleContext{Messages: []agentcontract.VisibleContextMessage{{Speaker: "user", Text: "ok"}, {Speaker: "user", Text: strings.Repeat("a", 25000)}}}}}
	if hasCompactableConversation(state) {
		t.Fatal("the message that can never be compacted started a compaction")
	}
}

func TestASummaryIsNotSentTheBytesOfAnImage(t *testing.T) {
	image := &agentcontract.AgentImagePart{MimeType: "image/png", DataBase64: strings.Repeat("A", 4000), Filename: "site.png"}
	state := agentTaskState{Request: AgentTurnRequest{InputParts: []AgentPart{{Type: "image", Image: image}}}}

	input := marshalEventBody(nonToolSummaryInput(state))

	if strings.Contains(input, "AAAA") || !strings.Contains(input, "site.png") || len(image.DataBase64) != 4000 {
		t.Fatalf("the summary should name the image without its bytes: %d characters", len(input))
	}
}
