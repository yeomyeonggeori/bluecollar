package loop

import (
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestOutcomeContractPreservesActiveGoalEvidence(t *testing.T) {
	contract := outcomeContractForRequest(
		AgentRequest{ActiveGoal: ActiveGoal{OutcomeContract: OutcomeContract{
			ExpectedResults: []ExpectedResult{{
				ID:              "deleted-task",
				Type:            ExpectedResultTypeMessage,
				Description:     "the task is deleted",
				Required:        true,
				AcceptanceHints: []string{"task_delete"},
			}},
		}}},
		IntakeDecision{
			Classification: IntakeClassificationBoundedTask,
			ExpectedResults: []ExpectedResult{{
				ID:              "deleted-file",
				Type:            ExpectedResultTypeMessage,
				Description:     "the file is deleted",
				Required:        true,
				AcceptanceHints: []string{"file_delete"},
			}},
		},
		false,
		nil,
	)

	if len(contract.ExpectedResults) != 1 || contract.ExpectedResults[0].ID != "deleted-task" {
		t.Fatalf("expected active goal expected results to remain authoritative, got %+v", contract.ExpectedResults)
	}
}

func TestOutcomeContractCreatesExpectedResultsForRequestedFile(t *testing.T) {
	contract := outcomeContractForRequest(
		AgentRequest{Prompt: "pptx make the file"},
		IntakeDecision{Classification: IntakeClassificationBoundedTask, RequestedOutputFormats: []string{".pptx"}},
		false,
		[]string{".pptx"},
	)

	if !expectedResultsContain(contract.ExpectedResults, ExpectedResultTypeFile, "file in the requested format") {
		t.Fatalf("expected file output contract, got %+v", contract.ExpectedResults)
	}
	if len(contract.ExpectedResults[0].AcceptanceHints) == 0 || contract.ExpectedResults[0].AcceptanceHints[0] != ".pptx" {
		t.Fatalf("expected suffix hint to be preserved, got %+v", contract.ExpectedResults)
	}
}

func TestResolvedInputDischargesAskInputContract(t *testing.T) {
	request := AgentRequest{
		ExistingTaskRunID: "task-1",
		ActiveGoal: ActiveGoal{
			TaskRunID: "task-1",
			Status:    ActiveGoalStatusWaitingUserInput,
		},
	}
	contract := OutcomeContract{
		ExpectedResults: []ExpectedResult{{
			ID:              "choice",
			Type:            ExpectedResultTypeMessage,
			Description:     "user choice",
			Required:        true,
			AcceptanceHints: []string{toolcontract.AskInputToolName},
		}, {
			ID:              "choice-update",
			Type:            ExpectedResultTypeMessage,
			Description:     "user choice applied",
			Required:        true,
			AcceptanceHints: []string{toolcontract.AskInputToolName, "task_update"},
		}},
	}

	resolvedContract := dischargeResolvedInputContract(request, TurnDecision{Route: TurnRouteContinueTask}, contract)

	if len(resolvedContract.ExpectedResults) != 1 ||
		len(resolvedContract.ExpectedResults[0].AcceptanceHints) != 1 ||
		resolvedContract.ExpectedResults[0].AcceptanceHints[0] != "task_update" {
		t.Fatalf("expected mixed expected result to retain its remaining hint, got %+v", resolvedContract.ExpectedResults)
	}
}

func TestUnresolvedInputKeepsAskInputContract(t *testing.T) {
	contract := OutcomeContract{
		ExpectedResults: []ExpectedResult{{
			ID:              "choice",
			Type:            ExpectedResultTypeMessage,
			Description:     "user choice",
			Required:        true,
			AcceptanceHints: []string{toolcontract.AskInputToolName},
		}},
	}
	request := AgentRequest{
		ExistingTaskRunID: "task-1",
		ActiveGoal: ActiveGoal{
			TaskRunID: "task-1",
			Status:    ActiveGoalStatusWaitingUserInput,
		},
	}

	for _, turnDecision := range []TurnDecision{{Route: TurnRouteStartTask}, {Route: TurnRouteAnswerQuestion}} {
		unresolvedContract := dischargeResolvedInputContract(request, turnDecision, contract)
		if !expectedResultsKeepAcceptanceHint(unresolvedContract.ExpectedResults, toolcontract.AskInputToolName) {
			t.Fatalf("expected route %s to preserve ask_input contract, got %+v", turnDecision.Route, unresolvedContract)
		}
	}
	request.ExistingTaskRunID = "task-2"
	mismatchedContract := dischargeResolvedInputContract(request, TurnDecision{Route: TurnRouteContinueTask}, contract)
	if !expectedResultsKeepAcceptanceHint(mismatchedContract.ExpectedResults, toolcontract.AskInputToolName) {
		t.Fatal("expected another task's continuation not to discharge ask_input")
	}
}

func expectedResultsKeepAcceptanceHint(results []ExpectedResult, acceptanceHint string) bool {
	return len(results) == 1 && stringSliceContains(results[0].AcceptanceHints, acceptanceHint)
}

func expectedResultsContain(results []ExpectedResult, resultType string, descriptionFragment string) bool {
	for _, result := range results {
		if result.Type == resultType && strings.Contains(result.Description, descriptionFragment) {
			return true
		}
	}
	return false
}

func TestAgentTurnToolSetExposesPinnedNonKernelTools(t *testing.T) {
	toolSet := testToolSet([]string{"web_search", "web_fetch", "bash", "write"})
	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{{Name: "presentation", ToolReferences: []string{"bash", "write"}}},
		SkillDecisions: []SkillSelectionDecision{{Name: "presentation", Status: "selected"}},
	}

	filteredToolSet := toolSetForAgentTurn(toolSet, instructionBundle, AgentRequest{
		Prompt:          "https://example.com use it to make the deck",
		PinnedToolNames: []string{"web_search", "web_fetch", "bash", "write"},
	}, ExecutionPlan{}, false, OutcomeContract{})

	for _, toolName := range []string{"bash", "write", "web_search", "web_fetch"} {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected pinned tool %s to remain available, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
}

func TestOutcomeContractKeepsActiveGoalFileRequirementForContinuation(t *testing.T) {
	request := AgentRequest{
		Prompt: "try again, it should work",
		ActiveGoal: ActiveGoal{OriginalInstruction: "make the quarterly report as a docx", OutcomeContract: OutcomeContract{
			RequiredAttachmentSuffixes: []string{".docx"},
		}},
	}

	contract := outcomeContractForRequest(request, IntakeDecision{Classification: IntakeClassificationBoundedTask, TaskShape: TaskShapeMaintenanceTask}, false, nil)

	if !stringSliceContains(contract.RequiredAttachmentSuffixes, ".docx") || contract.ArtifactRequirement != ArtifactRequirementRequired {
		t.Fatalf("expected an active continuation to keep its required docx attachment, got %+v", contract)
	}
	if !stringSliceContains(fileDeliveryToolNamesFor(contract), toolcontract.FileDeliverToolName) {
		t.Fatalf("expected an active continuation to expose file delivery, got %+v", fileDeliveryToolNamesFor(contract))
	}
}

func TestOutcomeContractPreservesGoalDuringApprovalContinuation(t *testing.T) {
	request := AgentRequest{
		Prompt: "check",
		ActiveGoal: ActiveGoal{OutcomeContract: OutcomeContract{
			ExpectedResults: []ExpectedResult{{
				ID:              "deleted-task",
				Type:            ExpectedResultTypeMessage,
				Description:     "the task is deleted",
				Required:        true,
				AcceptanceHints: []string{"task_delete"},
			}},
		}},
	}

	contract := outcomeContractForRequest(request, IntakeDecision{Classification: IntakeClassificationBoundedTask, TaskShape: TaskShapeMaintenanceTask}, false, nil)

	if len(contract.ExpectedResults) != 1 || !stringSliceContains(contract.ExpectedResults[0].AcceptanceHints, "task_delete") {
		t.Fatalf("expected task_delete expected result to remain, got %+v", contract)
	}
}

func TestAgentTurnToolSetExposesSendToolForActiveSendContinuation(t *testing.T) {
	toolSet := testToolSet([]string{"message_send", "write"})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{{
			Name:           "direct-message",
			ToolReferences: []string{"message_send"},
		}},
		SkillDecisions: []SkillSelectionDecision{{Name: "direct-message", Status: "selected"}},
	}
	request := AgentRequest{
		Prompt:          "do it again",
		PinnedToolNames: []string{"message_send"},
		ActiveGoal:      ActiveGoal{OriginalInstruction: "send Dana a DM saying test"},
	}

	filteredToolSet := toolSetForAgentTurn(toolSet, instructionBundle, request, ExecutionPlan{}, false, OutcomeContract{})

	if !filteredToolSet.IsAllowed("message_send") {
		t.Fatalf("expected pinned send tool to remain available for continuation, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestAgentTurnToolSetHidesUnrequestedSendToolForAttachmentFollowUp(t *testing.T) {
	toolSet := testToolSet([]string{"message_send", "file_preview", "file_read"})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{{
			Name:           "direct-message",
			ToolReferences: []string{"message_send"},
		}},
		SkillDecisions: []SkillSelectionDecision{{Name: "direct-message", Status: "selected"}},
	}
	request := AgentRequest{
		Prompt:          "let's try again",
		PinnedToolNames: []string{"file_preview"},
		VisibleContext: VisibleContext{
			Materials: []VisibleContextMaterial{{
				MaterialID:  "mattermost:file-1",
				Path:        "home/inbox/mattermost/direct/post/kim-intern-automation.html",
				ContentType: "text/html",
			}},
		},
	}

	filteredToolSet := toolSetForAgentTurn(toolSet, instructionBundle, request, ExecutionPlan{}, false, OutcomeContract{})

	if !filteredToolSet.IsAllowed("message_send") {
		t.Fatalf("expected selected direct send tool to remain available, got %+v", filteredToolSet.ListToolNames())
	}
	if !filteredToolSet.IsAllowed("file_preview") {
		t.Fatalf("expected attachment preview to remain available, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestAttachmentSuffixesComeFromStructuredOutputFormats(t *testing.T) {
	suffixes := attachmentSuffixesForRequestedOutputFormats([]string{"html", "pdf", "html"})

	if len(suffixes) != 2 || suffixes[0] != ".html" || suffixes[1] != ".pdf" {
		t.Fatalf("expected structured output format suffixes, got %+v", suffixes)
	}
}
