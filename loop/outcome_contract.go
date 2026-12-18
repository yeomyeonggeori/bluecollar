package loop

import (
	"strings"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func shouldBuildExecutionPlanForConfirmation(intakeDecision IntakeDecision) bool {
	return intakeDecision.Classification == IntakeClassificationBoundedTask &&
		intakeDecision.TaskShape == TaskShapeApprovalGatedTask
}

func requestLooksLikeSlidesArtifactWork(request AgentRequest) bool {
	return outcomeContractMentionsAttachmentSuffix(request.ActiveGoal.OutcomeContract, ".pptx") ||
		outcomeContractMentionsAttachmentSuffix(request.ActiveGoal.OutcomeContract, ".ppt")
}

func intakeDecisionRequestsVisualDeliverable(intakeDecision IntakeDecision) bool {
	for _, format := range intakeDecision.RequestedOutputFormats {
		switch strings.ToLower(strings.TrimSpace(format)) {
		case "pptx", "ppt", "html":
			return true
		}
	}
	return false
}

func outcomeContractMentionsAttachmentSuffix(contract OutcomeContract, suffix string) bool {
	normalizedSuffix := strings.ToLower(strings.TrimSpace(suffix))
	for _, candidateSuffix := range contract.RequiredAttachmentSuffixes {
		if strings.ToLower(strings.TrimSpace(candidateSuffix)) == normalizedSuffix {
			return true
		}
	}
	for _, result := range contract.ExpectedResults {
		for _, hint := range result.AcceptanceHints {
			if strings.ToLower(strings.TrimSpace(hint)) == normalizedSuffix {
				return true
			}
		}
	}
	return false
}

func selectedSkillNames(skillDecisions []SkillSelectionDecision) map[string]bool {
	selectedSkillName := map[string]bool{}
	for _, skillDecision := range skillDecisions {
		if skillDecision.Status == "selected" {
			selectedSkillName[skillDecision.Name] = true
		}
	}
	return selectedSkillName
}

func stringSet(values []string) map[string]bool {
	result := map[string]bool{}
	for _, value := range values {
		trimmedValue := strings.TrimSpace(value)
		if trimmedValue != "" {
			result[trimmedValue] = true
		}
	}
	return result
}

func outcomeContractForRequest(request AgentRequest, intakeDecision IntakeDecision, hasExecutionPlan bool, requiredAttachmentSuffixes []string) OutcomeContract {
	if OutcomeContractHasRequirements(request.ActiveGoal.OutcomeContract) {
		contract := request.ActiveGoal.OutcomeContract
		if strings.TrimSpace(contract.ArtifactRequirement) == "" || contract.ArtifactRequirement == ArtifactRequirementNone {
			contract.ArtifactRequirement = artifactRequirementForOutcomeContract(intakeDecision, contract)
		}
		return sanitizeOutcomeContract(contract)
	}
	contract := OutcomeContract{RequiredAttachmentSuffixes: append([]string{}, requiredAttachmentSuffixes...)}
	contract.ExpectedResults = expectedResultsForRequest(intakeDecision, requiredAttachmentSuffixes)
	contract.ArtifactRequirement = artifactRequirementForOutcomeContract(intakeDecision, contract)
	contract.Source = outcomeContractSource(hasExecutionPlan, requiredAttachmentSuffixes)
	return sanitizeOutcomeContract(contract)
}

func sanitizeOutcomeContract(contract OutcomeContract) OutcomeContract {
	contract = normalizeOutcomeContract(contract)
	if expectedResultIncludesType(contract, ExpectedResultTypeLink) && !outcomeContractExpectsFileResult(contract) {
		contract = removeImplicitFileContract(contract)
	}
	if outcomeContractRequiresPublicLinkOnly(contract) {
		contract.ArtifactRequirement = ArtifactRequirementNone
	}
	return normalizeOutcomeContract(contract)
}

func outcomeContractExpectsFileResult(contract OutcomeContract) bool {
	return len(contract.RequiredAttachmentSuffixes) > 0 || expectedResultIncludesType(contract, ExpectedResultTypeFile)
}

func removeImplicitFileContract(contract OutcomeContract) OutcomeContract {
	contract.RequiredAttachmentSuffixes = nil
	contract.ExpectedResults = removeExpectedResultsByType(contract.ExpectedResults, ExpectedResultTypeFile)
	return contract
}

func dischargeResolvedInputContract(request AgentRequest, turnDecision TurnDecision, contract OutcomeContract) OutcomeContract {
	if !resolvesActiveGoalInput(request, turnDecision) {
		return contract
	}
	contract.ExpectedResults = dischargeExpectedResultTool(contract.ExpectedResults, toolcontract.AskInputToolName)
	return normalizeOutcomeContract(contract)
}

func resolvesActiveGoalInput(request AgentRequest, turnDecision TurnDecision) bool {
	if request.ActiveGoal.Status != ActiveGoalStatusWaitingUserInput {
		return false
	}
	taskRunID := strings.TrimSpace(request.ActiveGoal.TaskRunID)
	if taskRunID == "" || taskRunID != strings.TrimSpace(request.ExistingTaskRunID) {
		return false
	}
	return turnDecision.Route == TurnRouteContinueTask || turnDecision.Route == TurnRouteReviseTask
}

func dischargeExpectedResultTool(results []ExpectedResult, toolName string) []ExpectedResult {
	filteredResults := []ExpectedResult{}
	for _, result := range results {
		if !expectedResultRequiresNamedTool(result, toolName) {
			filteredResults = append(filteredResults, result)
			continue
		}
		result.AcceptanceHints = removeToolName(result.AcceptanceHints, toolName)
		if len(result.AcceptanceHints) == 0 {
			continue
		}
		filteredResults = append(filteredResults, result)
	}
	return filteredResults
}

func expectedResultRequiresNamedTool(result ExpectedResult, toolName string) bool {
	for _, hint := range result.AcceptanceHints {
		if toolexposure.ToolNamesMatch(hint, toolName) {
			return true
		}
	}
	return false
}

func removeToolName(toolNames []string, removedToolName string) []string {
	values := []string{}
	for _, toolName := range toolNames {
		if !toolexposure.ToolNamesMatch(toolName, removedToolName) {
			values = appendUniqueStrings(values, toolName)
		}
	}
	return values
}

func removeExpectedResultsByType(results []ExpectedResult, removedType string) []ExpectedResult {
	filteredResults := []ExpectedResult{}
	for _, result := range results {
		if result.Type != removedType {
			filteredResults = append(filteredResults, result)
		}
	}
	return filteredResults
}

func expectedResultsForRequest(intakeDecision IntakeDecision, requiredAttachmentSuffixes []string) []ExpectedResult {
	results := append([]ExpectedResult{}, intakeDecision.ExpectedResults...)
	if len(requiredAttachmentSuffixes) > 0 {
		results = append(results, ExpectedResult{
			ID:              "attached-file",
			Type:            ExpectedResultTypeFile,
			Description:     "At least one file in the requested format is attached for the user",
			Required:        true,
			AcceptanceHints: appendUniqueStrings(requiredAttachmentSuffixes),
		})
	}
	if len(results) == 0 {
		return nil
	}
	results = append(results, ExpectedResult{
		ID:          finalMessageExpectedResultID,
		Type:        ExpectedResultTypeMessage,
		Description: "A final reply explaining the outcome of this task to the user",
		Required:    true,
	})
	return normalizeExpectedResults(results)
}

const finalMessageExpectedResultID = "final-message"

func appendExpectedResults(results []ExpectedResult, additionalResults ...ExpectedResult) []ExpectedResult {
	nextResults := append([]ExpectedResult{}, results...)
	nextResults = append(nextResults, additionalResults...)
	return normalizeExpectedResults(nextResults)
}

func artifactRequirementForOutcomeContract(intakeDecision IntakeDecision, contract OutcomeContract) string {
	if len(contract.RequiredAttachmentSuffixes) > 0 {
		return ArtifactRequirementRequired
	}
	if outcomeContractRequiresPublicLinkOnly(contract) {
		return ArtifactRequirementNone
	}
	for _, outputFormat := range intakeDecision.RequestedOutputFormats {
		if isArtifactOutputFormat(outputFormat) {
			return ArtifactRequirementPreferred
		}
	}
	return ArtifactRequirementNone
}

func outcomeContractRequiresPublicLinkOnly(contract OutcomeContract) bool {
	hasLinkResult := false
	for _, result := range normalizeExpectedResults(contract.ExpectedResults) {
		if !result.Required {
			continue
		}
		switch result.Type {
		case ExpectedResultTypeFile:
			return false
		case ExpectedResultTypeLink:
			hasLinkResult = true
		}
	}
	return hasLinkResult
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == target {
			return true
		}
	}
	return false
}

func isArtifactOutputFormat(value string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(value, "."))) {
	case "pdf", "ppt", "pptx", "doc", "docx", "xls", "xlsx", "csv", "tsv", "html", "zip", "png", "jpg", "jpeg":
		return true
	default:
		return false
	}
}

func isSendEvidenceTool(toolSet *toolcontract.ToolSet, toolName string) bool {
	toolDefinition, isFound := toolDefinitionForName(toolSet, toolName)
	return isFound && toolDefinition.SideEffectClass == toolcontract.ToolSideEffectExternalSend
}

func toolDefinitionForName(toolSet *toolcontract.ToolSet, toolName string) (toolcontract.ToolDefinition, bool) {
	if toolSet == nil {
		return toolcontract.ToolDefinition{}, false
	}
	return toolSet.ToolDefinition(strings.TrimSpace(toolName))
}

func outcomeContractSource(hasExecutionPlan bool, requiredAttachmentSuffixes []string) string {
	sources := []string{}
	if hasExecutionPlan {
		sources = append(sources, "execution_plan")
	}
	if len(requiredAttachmentSuffixes) > 0 {
		sources = append(sources, "requested_output")
	}
	if len(sources) == 0 {
		return "explicit_request"
	}
	return strings.Join(sources, "+")
}

func activeGoalForTurn(request AgentRequest, outcomeContract OutcomeContract, executionPlan ExecutionPlan, hasExecutionPlan bool) ActiveGoal {
	activeGoal := request.ActiveGoal
	activeGoal.SelectedToolNames = appendUniqueStrings(activeGoal.SelectedToolNames, request.PinnedToolNames...)
	activeGoal.SelectedSkillNames = appendUniqueStrings(activeGoal.SelectedSkillNames, request.PinnedSkillNames...)
	activeGoal.OutcomeContract = normalizeOutcomeContract(outcomeContract)
	if strings.TrimSpace(activeGoal.OriginalInstruction) == "" {
		activeGoal.OriginalInstruction = strings.TrimSpace(request.Prompt)
	}
	if hasExecutionPlan {
		activeGoal.OriginalInstruction = firstNonEmptyString(executionPlan.OriginalInstruction, activeGoal.OriginalInstruction)
		activeGoal.CurrentObjective = firstNonEmptyString(executionPlan.Summary, activeGoal.CurrentObjective)
		activeGoal.MissingInformation = append([]string{}, executionPlan.MissingInformation...)
	}
	if activeGoal.Status == "" {
		activeGoal.Status = ActiveGoalStatusActive
	}
	return activeGoal
}

func selectedSkillNameList(skillDecisions []SkillSelectionDecision) []string {
	selectedNames := []string{}
	for _, skillDecision := range skillDecisions {
		if skillDecision.Status == "selected" {
			selectedNames = appendUniqueStrings(selectedNames, skillDecision.Name)
		}
	}
	return selectedNames
}

func activeGoalFromExecutionPlan(taskRunID string, executionPlan ExecutionPlan, status ActiveGoalStatus, requiredAttachmentSuffixes []string) ActiveGoal {
	outcomeContract := normalizeOutcomeContract(OutcomeContract{
		RequiredAttachmentSuffixes: append([]string{}, requiredAttachmentSuffixes...),
		Source:                     "execution_plan",
	})
	return ActiveGoal{
		GoalID:              strings.TrimSpace(taskRunID),
		TaskRunID:           strings.TrimSpace(taskRunID),
		OriginalInstruction: strings.TrimSpace(executionPlan.OriginalInstruction),
		CurrentObjective:    strings.TrimSpace(executionPlan.Summary),
		MissingInformation:  append([]string{}, executionPlan.MissingInformation...),
		OutcomeContract:     outcomeContract,
		Status:              status,
	}
}

func activeGoalFromIntakeOnly(routing turnclassification.Routing, taskRunID string, request AgentRequest, intakeDecision IntakeDecision, status agentcontract.TaskStatus) ActiveGoal {
	goal := ActiveGoal{}
	if canPreserveIntakeGoal(routing, taskRunID, request) {
		goal = request.ActiveGoal
	}
	goal.GoalID = strings.TrimSpace(taskRunID)
	goal.TaskRunID = strings.TrimSpace(taskRunID)
	goal.OriginalInstruction = firstNonEmptyString(goal.OriginalInstruction, request.Prompt)
	goal.CurrentObjective = firstNonEmptyString(intakeDecision.Reason, goal.CurrentObjective)
	goal.Status = activeGoalStatusForTaskStatus(status)
	if !OutcomeContractHasRequirements(goal.OutcomeContract) {
		goal.OutcomeContract.ExpectedResults = turnclassification.NormalizeExpectedResults(intakeDecision.ExpectedResults)
		goal.OutcomeContract.RequiredAttachmentSuffixes = attachmentSuffixesForRequestedOutputFormats(intakeDecision.RequestedOutputFormats)
	}
	goal.SelectedToolNames = appendUniqueStrings(goal.SelectedToolNames, registeredToolNamesOnly(request.ToolSet, request.PinnedToolNames)...)
	goal.SelectedSkillNames = appendUniqueStrings(goal.SelectedSkillNames, request.PinnedSkillNames...)
	return goal
}

func canPreserveIntakeGoal(routing turnclassification.Routing, taskRunID string, request AgentRequest) bool {
	if strings.TrimSpace(request.ActiveGoal.TaskRunID) != strings.TrimSpace(taskRunID) {
		return false
	}
	decision := routing.Decision
	if decision == nil {
		return true
	}
	route := decision.Route
	return route != TurnRouteStartTask && route != TurnRouteReviseTask
}

func activeGoalStatusForTaskStatus(status agentcontract.TaskStatus) ActiveGoalStatus {
	switch status {
	case agentcontract.TaskStatusWaitingUserInput:
		return ActiveGoalStatusWaitingUserInput
	case agentcontract.TaskStatusWaitingApproval:
		return ActiveGoalStatusWaitingApproval
	case agentcontract.TaskStatusCompleted:
		return ActiveGoalStatusCompleted
	case agentcontract.TaskStatusBlocked, agentcontract.TaskStatusFailed, agentcontract.TaskStatusCancelled:
		return ActiveGoalStatusBlocked
	default:
		return ActiveGoalStatusActive
	}
}

func activeGoalEventNameForTaskStatus(status agentcontract.TaskStatus) string {
	switch status {
	case agentcontract.TaskStatusWaitingUserInput:
		return agentcontract.TaskEventAgentGoalWaitingUserInput
	case agentcontract.TaskStatusWaitingApproval:
		return agentcontract.TaskEventAgentGoalWaitingApproval
	case agentcontract.TaskStatusCompleted:
		return agentcontract.TaskEventAgentGoalCompleted
	case agentcontract.TaskStatusBlocked, agentcontract.TaskStatusFailed, agentcontract.TaskStatusCancelled:
		return agentcontract.TaskEventAgentGoalBlocked
	default:
		return agentcontract.TaskEventAgentGoalUpdated
	}
}

func attachmentSuffixesForRequestedOutputFormats(formats []string) []string {
	suffixes := []string{}
	for _, format := range normalizeRequestedOutputFormats(formats) {
		switch format {
		case "html":
			suffixes = append(suffixes, ".html")
		case "pptx":
			suffixes = append(suffixes, ".pptx")
		case "pdf":
			suffixes = append(suffixes, ".pdf")
		case "txt":
			suffixes = append(suffixes, ".txt")
		case "docx":
			suffixes = append(suffixes, ".docx")
		case "xlsx":
			suffixes = append(suffixes, ".xlsx")
		case "csv":
			suffixes = append(suffixes, ".csv")
		case "json":
			suffixes = append(suffixes, ".json")
		}
	}
	return suffixes
}

func expectedResultIncludesType(outcomeContract OutcomeContract, resultType string) bool {
	for _, expectedResult := range outcomeContract.ExpectedResults {
		if strings.TrimSpace(expectedResult.Type) == resultType {
			return true
		}
	}
	return false
}
