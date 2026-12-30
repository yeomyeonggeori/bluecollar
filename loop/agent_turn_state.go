package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const maximumAgentActionCorrectionCount = 2

const maximumConsecutiveUnreadableActionCount = 3

const refusalsThatWithdrawFinish = 2

const refusalsThatOfferTheExit = 3

type agentAction = turnActionDocument

type agentTaskState struct {
	PendingBatchedActions              []turnActionDocument
	PendingBatchedToolNames            []string
	PendingBatchedToolExposure         ToolExposureEvent
	TaskRunID                          string
	Status                             agentcontract.TaskStatus
	Request                            AgentTurnRequest
	Options                            TurnOptions
	Observations                       []turnObservation
	Attachments                        []toolcontract.FileAttachment
	ExecutionState                     ExecutionState
	ContextSummary                     TaskContextSummary
	IterationCount                     int
	ToolCallCount                      int
	GrantedTaskLevel                   TaskLevel
	TurnStartedAt                      time.Time
	LastModelMessage                   string
	CompletionIntentToolName           string
	ShouldRestrictNextActionToTerminal bool
	DidNudgePlan                       bool
	SystemInstruction                  SystemInstruction
	ActivePlanStepTitle                string
	PlanStepToolNames                  []string
	DeliveredAttachmentPaths           []string
	StepExposure                       stepToolExposure
	StartingToolNames                  []string
}

type stepToolExposure struct {
	Key      string
	ToolSet  *toolcontract.ToolSet
	Exposure ToolExposureEvent
}

func (state agentTaskState) systemInstructionText() string {
	return state.systemInstruction().Text()
}

func (state agentTaskState) systemInstruction() SystemInstruction {
	if len(state.SystemInstruction.Sections) > 0 {
		return state.SystemInstruction
	}
	return systemInstructionFor(state.Options, state.Request)
}

func (state agentTaskState) didExtendBudgetOneLevel() bool {
	return state.GrantedTaskLevel != ""
}

func (state agentTaskState) budgetTaskLevel() TaskLevel {
	if state.GrantedTaskLevel != "" {
		return state.GrantedTaskLevel
	}
	return state.Request.TaskLevel
}

func buildInitialAgentTaskState(request AgentTurnRequest, options TurnOptions, taskRunID string) agentTaskState {
	if request.TurnStartedAt.IsZero() {
		request.TurnStartedAt = time.Now().Add(-2 * time.Second)
	}
	normalizedOptions := normalizeTurnOptions(options)
	return agentTaskState{
		TaskRunID:         taskRunID,
		Status:            agentcontract.TaskStatusRunning,
		Request:           request,
		Options:           normalizedOptions,
		SystemInstruction: systemInstructionFor(normalizedOptions, request),
		TurnStartedAt:     request.TurnStartedAt,
		Observations:      []turnObservation{},
		Attachments:       []toolcontract.FileAttachment{},
		ToolCallCount:     0,
		IterationCount:    0,
	}
}

func agentTaskStateForTurn(request AgentTurnRequest, options TurnOptions, taskRun agentcontract.TaskRun, events []agentcontract.TaskEvent, isPausedTaskResume bool) (agentTaskState, error) {
	if !request.IsRuntimeRestartResume && !isPausedTaskResume {
		state := buildInitialAgentTaskState(request, options, taskRun.TaskRunID)
		state.Status = taskRun.Status
		return state, nil
	}
	state, errorValue := restoreAgentTaskState(request, options, taskRun, events)
	if request.IsRuntimeRestartResume {
		state.StartingToolNames = startingToolNamesFromTaskEvents(events)
	}
	return state, errorValue
}

func restoreAgentTaskState(request AgentTurnRequest, options TurnOptions, taskRun agentcontract.TaskRun, events []agentcontract.TaskEvent) (agentTaskState, error) {
	if shouldCleanRestartRestoredTask(events) {
		return cleanRestartedAgentTaskState(request, options, taskRun, events), nil
	}
	state := buildInitialAgentTaskState(request, options, taskRun.TaskRunID)
	state.Status = taskRun.Status
	state.ContextSummary = taskContextSummaryFromTaskEvents(events)
	state.Observations = observationsFromCheckpointAndTaskEvents(state.ContextSummary, events)
	if userResumeClearsInheritedFailureDebt(request, state.Observations) {
		state.Observations = observationsWithoutFailures(state.Observations)
	}
	state.Observations = withCallsLeftBehind(state.Observations, events)
	state.Observations = withApprovedCallsNotYetRun(state.Observations, events)
	state.Attachments = attachmentsFromObservations(state.Observations)
	state.DeliveredAttachmentPaths = deliveredAttachmentPathsFromTaskEvents(events)
	planStepSelection := planStepSelectionFromTaskEvents(events)
	state.ActivePlanStepTitle = planStepSelection.Step
	state.PlanStepToolNames = planStepSelection.ToolNames
	state.ExecutionState = executionStateFromTaskEvents(events)
	state.ToolCallCount = state.ContextSummary.CompactedToolCallCount + successfulToolCallCount(state.Observations)
	state.IterationCount = state.ContextSummary.CompactedObservationCount + len(state.Observations)
	return state, nil
}

func observationsFromCheckpointAndTaskEvents(checkpoint TaskContextSummary, events []agentcontract.TaskEvent) []turnObservation {
	if !checkpoint.accountsForTaskEvents() {
		return observationsFromTaskEvents(events)
	}
	checkpointedIDs := stringSet(slices.Concat(observationIDsOf(checkpoint.RetainedObservations), checkpoint.CompactedObservationIDs, checkpoint.OmittedToolObservationIDs))
	observations := append([]turnObservation{}, checkpoint.RetainedObservations...)
	for _, observation := range observationsFromTaskEvents(taskEventsExcept(events, checkpoint.AccountedTaskEventIDs)) {
		if !checkpointedIDs[observation.ObservationID] {
			observations = append(observations, observation)
		}
	}
	return observations
}

func taskEventsExcept(events []agentcontract.TaskEvent, excludedTaskEventIDs []string) []agentcontract.TaskEvent {
	accountedTaskEventIDs := stringSet(excludedTaskEventIDs)
	remainingEvents := []agentcontract.TaskEvent{}
	for _, event := range events {
		if accountedTaskEventIDs[event.TaskEventID] {
			continue
		}
		remainingEvents = append(remainingEvents, event)
	}
	return remainingEvents
}

func userResumeClearsInheritedFailureDebt(request AgentTurnRequest, observations []turnObservation) bool {
	if !request.IsRuntimeRestartResume {
		return false
	}
	_, hasFailureDebt := activeFailureDebt(observations)
	return hasFailureDebt
}

func observationsWithoutFailures(observations []turnObservation) []turnObservation {
	retained := make([]turnObservation, 0, len(observations))
	for _, observation := range observations {
		if observation.Failed() {
			continue
		}
		retained = append(retained, observation)
	}
	return retained
}

func shouldCleanRestartRestoredTask(events []agentcontract.TaskEvent) bool {
	return len(eventsOfCurrentAttempt(events)) < len(events)
}

// A clean restart numbers its observations from the start again, so what the stalled attempt
// summarized or trimmed by id says nothing about the attempt that follows it.
func eventsOfCurrentAttempt(events []agentcontract.TaskEvent) []agentcontract.TaskEvent {
	lastStallIndex := -1
	for index, event := range events {
		switch event.Name {
		case agentcontract.TaskEventAgentNoProgressLoopStopped, agentcontract.TaskEventAgentNoProgressLoopPaused, agentcontract.TaskEventAgentLimitStop:
			lastStallIndex = index
		}
	}
	if lastStallIndex == -1 {
		return events
	}
	for index := lastStallIndex + 1; index < len(events); index++ {
		if events[index].Name == agentcontract.TaskEventAgentSteerReceived || events[index].Name == agentcontract.TaskEventTaskSteerRequested {
			return events[lastStallIndex+1:]
		}
	}
	return events
}

func cleanRestartedAgentTaskState(request AgentTurnRequest, options TurnOptions, taskRun agentcontract.TaskRun, events []agentcontract.TaskEvent) agentTaskState {
	state := buildInitialAgentTaskState(scrubRestoredGoalContext(request), options, taskRun.TaskRunID)
	state.Status = taskRun.Status
	durableObservations := durableDeliveryObservations(events)
	state.Observations = withApprovedCallsNotYetRun(append(durableObservations, regroundingObservation(len(durableObservations)+1, producedSourcePaths(events))), events)
	state.Attachments = attachmentsFromObservations(state.Observations)
	state.DeliveredAttachmentPaths = deliveredAttachmentPathsFromTaskEvents(events)
	return state
}

func scrubRestoredGoalContext(request AgentTurnRequest) AgentTurnRequest {
	request.ActiveGoal.KnownContext = []string{"The prior attempt on this task stalled and its working notes were cleared. Ignore the earlier trajectory and earlier tool outputs; re-ground from the current workspace state: read the deliverable source and any build or review output already saved on disk, and continue improving that same source in place rather than recreating it from scratch."}
	return request
}

func durableDeliveryObservations(events []agentcontract.TaskEvent) []turnObservation {
	durable := []turnObservation{}
	for _, observation := range observationsFromTaskEvents(events) {
		if observation.Failed() {
			continue
		}
		if isDurableDeliveryObservation(observation) {
			durable = append(durable, observation)
		}
	}
	return durable
}

// producedSourcePaths recovers the workspace paths the model was writing or
// editing before the restart, taken from the small result of each successful
// write/edit (path only, never the file body, so no stale content is
// carried forward). Surfacing them structurally lets the restart continue the
// exact same source in place instead of guessing what it was building.
func producedSourcePaths(events []agentcontract.TaskEvent) []string {
	const maxSourcePaths = 8
	seen := map[string]bool{}
	paths := []string{}
	addPath := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] || len(paths) >= maxSourcePaths {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	}
	for _, observation := range observationsFromTaskEvents(events) {
		if observation.Failed() {
			continue
		}
		switch strings.TrimSpace(observation.Tool) {
		case toolcontract.WriteToolName:
			var result struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(observation.StructuredOutput(), &result) == nil {
				addPath(result.Path)
			}
		case toolcontract.EditToolName:
			var result struct {
				EditedFiles []string `json:"editedFiles"`
			}
			if json.Unmarshal(observation.StructuredOutput(), &result) == nil {
				for _, path := range result.EditedFiles {
					addPath(path)
				}
			}
		}
	}
	return paths
}

func isDurableDeliveryObservation(observation turnObservation) bool {
	return len(observation.Attachments) > 0
}

func regroundingObservation(index int, sourcePaths []string) turnObservation {
	message := "The previous attempt on this task stalled without finishing, and its working notes were cleared to avoid repeating the same mistakes. Your file edits on disk are preserved. Re-ground before acting: read the deliverable source you were producing on disk and any build or review output saved beside it, then continue that same workflow — improve the existing source in place rather than recreating it from scratch. If a build, review, or quality score already exists on disk, treat it as your target and iterate toward it. Do not trust earlier tool outputs; verify the current state first."
	if len(sourcePaths) > 0 {
		message += " The source files you were producing are: " + strings.Join(sourcePaths, ", ") + ". Read these first and keep improving them in place."
	}
	observation := newContentObservation(nextObservationID(index), "policy", "", marshalEventBody(map[string]string{
		"regrounded": "true",
		"directive":  message,
	}))
	observation.Summary = message
	return observation
}

func modelCallableToolSet(toolSet *toolcontract.ToolSet, restrictToTerminalActionsOnly bool) *toolcontract.ToolSet {
	if restrictToTerminalActionsOnly {
		return nil
	}
	return toolSet
}

func shouldExposeFailAction(state agentTaskState) bool {
	if completionGateHasRefusedEnough(state.Observations) {
		return true
	}
	if declinedToClaimSuccess(state.Observations) {
		return true
	}
	if _, hasFailureDebt := activeFailureDebt(state.Observations); hasFailureDebt {
		return true
	}
	return turnIsAlreadyWrappingUp(state)
}

// Nothing the runtime can see has gone wrong, so there is nothing to fail about yet. An error
// raised inside a tool call that succeeded never becomes failure debt, which is exactly the
// state in which the exit used to be the one thing on offer. It comes back when the turn is
// already being told to wrap up.
// Told this many times that what it did is not the task, an agent needs to be able to say it
// cannot do the task. Recovery being possible is not the same as the task being possible, and
// while it is possible the exit is otherwise never on the menu.
// This refusal is not evidence_missing, so it never reaches the count above.
func declinedToClaimSuccess(observations []turnObservation) bool {
	for _, observation := range observations {
		if observation.PolicyCode == policyCodeGoalNotClaimedSatisfied {
			return true
		}
	}
	return false
}

func completionGateHasRefusedEnough(observations []turnObservation) bool {
	return completionRefusalCount(observations) >= refusalsThatOfferTheExit
}

func completionRefusalCount(observations []turnObservation) int {
	count := 0
	for _, observation := range observations {
		if observation.Action == "evidence_missing" {
			count++
		}
	}
	return count
}

func turnIsAlreadyWrappingUp(state agentTaskState) bool {
	return limitUsageReached(state.IterationCount, state.Options.MaxIterationCount, wrapUpThresholdPercent) ||
		limitUsageReached(state.ToolCallCount, state.Options.MaxToolCallCount, wrapUpThresholdPercent)
}

// A refusal the agent answers with the same finish is the refusal saying nothing. Withdrawing
// the action leaves the work and the exit, which is the choice the refusal was describing.
func finishKeepsBeingRefusedWithNothingDoneBetween(observations []turnObservation) bool {
	refusalCount := 0
	for index := len(observations) - 1; index >= 0; index-- {
		observation := observations[index]
		if !observation.Failed() && strings.TrimSpace(observation.Tool) != "" {
			break
		}
		if observation.Action == "evidence_missing" {
			refusalCount++
		}
	}
	return refusalCount >= refusalsThatWithdrawFinish
}

func finishWasRejectedWithoutAnyToolEvidence(observations []turnObservation) bool {
	if len(observations) == 0 {
		return false
	}
	latestObservation := observations[len(observations)-1]
	if latestObservation.Action != "evidence_missing" {
		return false
	}
	switch latestObservation.PolicyCode {
	case "attachment_missing", "attachment_invalid":
		return true
	}
	for _, observation := range observations {
		if !observation.Failed() && strings.TrimSpace(observation.Tool) != "" {
			return false
		}
	}
	return true
}

func ParseAgentActionResponse(response model.StructuredResponse) (agentAction, error) {
	content, errorValue := normalizeAgentActionResponseContent([]byte(response.Content))
	if errorValue != nil {
		return turnActionDocument{}, errorValue
	}
	var actionDocument turnActionDocument
	if decodeError := json.Unmarshal(content, &actionDocument); decodeError != nil {
		return turnActionDocument{}, actionDecodeError(content, decodeError)
	}
	return normalizeParsedAction(actionDocument), nil
}

func actionDecodeError(content []byte, decodeError error) error {
	fieldNames := wrongTypedActionFieldNames(content)
	if len(fieldNames) == 0 {
		return decodeError
	}
	return wrongTypedActionFieldError{fieldNames: fieldNames}
}

func wrongTypedActionFieldNames(content []byte) []string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(content, &fields) != nil {
		return nil
	}
	fieldNames := []string{}
	for fieldName, fieldValue := range fields {
		if fieldReadsIntoActionDocument(fieldName, fieldValue) {
			continue
		}
		fieldNames = append(fieldNames, fieldName)
	}
	sort.Strings(fieldNames)
	return fieldNames
}

func fieldReadsIntoActionDocument(fieldName string, fieldValue json.RawMessage) bool {
	document, errorValue := json.Marshal(map[string]json.RawMessage{fieldName: fieldValue})
	if errorValue != nil {
		return false
	}
	return json.Unmarshal(document, &turnActionDocument{}) == nil
}

type wrongTypedActionFieldError struct {
	fieldNames []string
}

func (errorValue wrongTypedActionFieldError) Error() string {
	return "action fields carry a type the schema does not declare: " + strings.Join(errorValue.fieldNames, ", ")
}

func (errorValue wrongTypedActionFieldError) Unwrap() error {
	return unreadableModelActionError{reason: errorValue.Error()}
}

func normalizeAgentActionResponseContent(content []byte) ([]byte, error) {
	var document map[string]json.RawMessage
	if errorValue := json.Unmarshal(content, &document); errorValue != nil {
		return nil, errorValue
	}
	if _, hasAction := document["action"]; hasAction {
		return normalizeAgentActionResponseScalarContent(content)
	}
	candidateAction, candidateCount := agentActionResponseCandidate(document)
	if candidateCount == 0 {
		return normalizeAgentActionResponseScalarContent(content)
	}
	if candidateCount > 1 {
		return nil, errors.New("action response contains multiple candidate action blocks")
	}
	injectedContent, errorValue := injectAgentActionResponseCandidate(document, candidateAction)
	if errorValue != nil {
		return nil, errorValue
	}
	return normalizeAgentActionResponseScalarContent(injectedContent)
}

func agentActionResponseCandidate(document map[string]json.RawMessage) (string, int) {
	actionNames := []string{"reply", "continue", "fail"}
	candidateAction := ""
	candidateCount := 0
	for _, actionName := range actionNames {
		if _, isPresent := document[actionName]; !isPresent {
			continue
		}
		candidateAction = actionName
		candidateCount++
	}
	return candidateAction, candidateCount
}

func injectAgentActionResponseCandidate(document map[string]json.RawMessage, actionName string) ([]byte, error) {
	normalizedDocument := map[string]json.RawMessage{}
	for fieldName, fieldValue := range document {
		normalizedDocument[fieldName] = fieldValue
	}
	var nestedDocument map[string]json.RawMessage
	if json.Unmarshal(document[actionName], &nestedDocument) == nil {
		for fieldName, fieldValue := range nestedDocument {
			if _, isPresent := normalizedDocument[fieldName]; isPresent {
				continue
			}
			normalizedDocument[fieldName] = fieldValue
		}
	}
	actionValue, errorValue := json.Marshal(actionName)
	if errorValue != nil {
		return nil, errorValue
	}
	normalizedDocument["action"] = actionValue
	return json.Marshal(normalizedDocument)
}

func normalizeAgentActionResponseScalarContent(content []byte) ([]byte, error) {
	var document map[string]json.RawMessage
	if errorValue := json.Unmarshal(content, &document); errorValue != nil {
		return nil, errorValue
	}
	if !normalizeJSONStringBooleanField(document, "goalSatisfied") {
		return content, nil
	}
	return json.Marshal(document)
}

func normalizeJSONStringBooleanField(document map[string]json.RawMessage, fieldName string) bool {
	fieldValue, isPresent := document[fieldName]
	if !isPresent {
		return false
	}
	var stringValue string
	if errorValue := json.Unmarshal(fieldValue, &stringValue); errorValue != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(stringValue)) {
	case "true":
		document[fieldName] = json.RawMessage("true")
		return true
	case "false":
		document[fieldName] = json.RawMessage("false")
		return true
	default:
		return false
	}
}

func normalizeParsedAction(actionDocument turnActionDocument) turnActionDocument {
	action := strings.TrimSpace(actionDocument.Action)
	switch action {
	case "continue":
		actionDocument.Action = "continue"
		actionDocument.ToolName = strings.TrimSpace(actionDocument.ToolName)
	case "reply":
		actionDocument.Action = "reply"
		if actionDocument.Final {
			actionDocument.Action = "finish"
		}
	default:
		actionDocument.Action = action
	}
	return actionDocument
}

func DecideAgentAction(ctx context.Context, languageModel model.LanguageModelProvider, state agentTaskState) (agentAction, error) {
	chatCompleter, isAvailable := model.ResolveTextChatCompleter(languageModel)
	if !isAvailable {
		return turnActionDocument{}, fmt.Errorf("language model %T offers no chat completion, which choosing an agent action needs", languageModel)
	}
	chatRequest, errorValue := nativeAgentActionRequest(state)
	if errorValue != nil {
		return turnActionDocument{}, errorValue
	}
	return decideAgentActionWithChat(ctx, chatCompleter, chatRequest, state)
}

func decideAgentActionWithChat(ctx context.Context, chatCompleter model.ChatCompleter, request model.ChatCompletionRequest, state agentTaskState) (agentAction, error) {
	currentRequest := request
	listedToolNames := toolDefinitionNames(agentActionMenu(state).toolDefinitions)
	for correctionCount := 0; ; correctionCount++ {
		response, errorValue := chatCompleter.GenerateChatCompletion(ctx, currentRequest)
		if errorValue == nil {
			errorValue = providerFailureOf(response)
		}
		if errorValue == nil {
			action, parseError := parseNativeAgentActionResponse(response, nativeMenu{tools: currentRequest.Tools, listedToolNames: listedToolNames, closedActions: closedActionsFor(state)})
			if parseError == nil {
				return action, nil
			}
			retryRequest, canRetry := correctedAgentActionRequest(currentRequest, nativeActionParseCorrection(parseError), correctionCount, listedToolNames)
			if !canRetry {
				return turnActionDocument{}, parseError
			}
			currentRequest = retryRequest
			continue
		}
		if errors.Is(errorValue, context.Canceled) || errors.Is(errorValue, context.DeadlineExceeded) || ctx.Err() != nil {
			return turnActionDocument{}, errorValue
		}
		correction, isCorrectable := model.StructuredOutputCorrectionFromError(errorValue)
		if !isCorrectable {
			return turnActionDocument{}, errorValue
		}
		retryRequest, canRetry := correctedAgentActionRequest(currentRequest, correction, correctionCount, listedToolNames)
		if !canRetry {
			return turnActionDocument{}, errorValue
		}
		currentRequest = retryRequest
	}
}

func correctedAgentActionRequest(request model.ChatCompletionRequest, correction model.StructuredOutputCorrection, correctionCount int, listedToolNames []string) (model.ChatCompletionRequest, bool) {
	if correctionCount >= maximumAgentActionCorrectionCount {
		return model.ChatCompletionRequest{}, false
	}
	return retryAgentActionChatCompletionRequest(request, correction, listedToolNames)
}

func retryAgentActionChatCompletionRequest(request model.ChatCompletionRequest, correction model.StructuredOutputCorrection, listedToolNames []string) (model.ChatCompletionRequest, bool) {
	retryRequest := request
	retryRequest.Messages = append([]model.ChatCompletionMessage{}, request.Messages...)
	retryRequest.Messages = append(retryRequest.Messages, runtimeTurn("correction", agentActionCorrectionMessage(correction)))
	toolName := strings.TrimSpace(correction.Diagnostic.ToolName)
	if toolName == "" {
		if correction.Diagnostic.Category != model.StructuredOutputDiagnosticFinishReason ||
			correction.Diagnostic.FinishReason != model.StructuredOutputDiagnosticFinishStop {
			return retryRequest, true
		}
		return requireAnyAgentActionCall(retryRequest), true
	}
	return restrictAgentActionChatCompletionRequest(retryRequest, nativeMenu{tools: retryRequest.Tools, listedToolNames: listedToolNames}.toolThatCalls(toolName))
}

func requireAnyAgentActionCall(request model.ChatCompletionRequest) model.ChatCompletionRequest {
	request.ToolChoice = json.RawMessage(`"required"`)
	return request
}

func restrictAgentActionChatCompletionRequest(request model.ChatCompletionRequest, toolName string) (model.ChatCompletionRequest, bool) {
	for _, tool := range request.Tools {
		if tool.Function.Name != toolName {
			continue
		}
		request.Tools = []model.ChatCompletionTool{tool}
		request.ToolChoice = json.RawMessage(`"required"`)
		request.ParallelToolCalls = false
		return request, true
	}
	return model.ChatCompletionRequest{}, false
}

func nativeActionParseCorrection(parseError error) model.StructuredOutputCorrection {
	var unreadableError unreadableModelActionError
	if errors.As(parseError, &unreadableError) && unreadableError.silentFinishReason != "" {
		return model.StructuredOutputCorrection{
			Diagnostic: model.StructuredOutputDiagnostic{
				Category:     model.StructuredOutputDiagnosticFinishReason,
				FinishReason: unreadableError.silentFinishReason,
			},
		}
	}
	return model.StructuredOutputCorrection{
		Diagnostic: model.StructuredOutputDiagnostic{
			Category:         model.StructuredOutputDiagnosticSchemaValidation,
			ValidationIssues: actionParseValidationIssues(parseError),
		},
	}
}

func actionParseValidationIssues(parseError error) []model.StructuredOutputValidationIssue {
	var wrongTypedFields wrongTypedActionFieldError
	if !errors.As(parseError, &wrongTypedFields) {
		return []model.StructuredOutputValidationIssue{{FieldPath: parseError.Error()}}
	}
	issues := make([]model.StructuredOutputValidationIssue, 0, len(wrongTypedFields.fieldNames))
	for _, fieldName := range wrongTypedFields.fieldNames {
		issues = append(issues, model.StructuredOutputValidationIssue{FieldPath: fieldName, Code: model.StructuredOutputValidationType})
	}
	return issues
}

func agentActionCorrectionMessage(correction model.StructuredOutputCorrection) string {
	diagnostic := correction.Diagnostic
	messageParts := []string{
		"The previous native action response was invalid.",
		"Return exactly one valid tool call.",
		"Diagnostic category: " + string(diagnostic.Category) + ".",
	}
	if diagnostic.ToolName != "" {
		messageParts = append(messageParts, "Expected tool: "+diagnostic.ToolName+".")
	}
	if diagnostic.FinishReason != "" {
		messageParts = append(messageParts, "Observed finish reason: "+string(diagnostic.FinishReason)+".")
	}
	for _, issue := range diagnostic.ValidationIssues {
		messageParts = append(messageParts, "Validation issue: "+issue.FieldPath+" ("+string(issue.Code)+").")
	}
	return strings.Join(messageParts, " ")
}

func nativeAgentActionRequest(state agentTaskState) (model.ChatCompletionRequest, error) {
	request := model.ChatCompletionRequest{
		SchemaName:        agentActionSchemaName,
		Messages:          nativeAgentActionMessages(state),
		ParallelToolCalls: true,
		GenerationOptions: state.Options.GenerationOptions,
	}
	tools, errorValue := agentActionTools(agentActionMenu(state))
	request.Tools = tools
	if isFinishedFileOwed(state.Observations) {
		request = requireAnyAgentActionCall(request)
	}
	return request, errorValue
}

func nativeAgentActionMessages(state agentTaskState) []model.ChatCompletionMessage {
	failureFacts := buildFailureReportFacts(state.Observations, state.Options.RecoveryBudget)
	_, hasFailureDebt := activeFailureDebt(state.Observations)
	parts := (PromptAssembler{}).buildNativeTurnParts(state.Request, state.Observations, state.systemInstruction(), state.ExecutionState)
	transcript := toolCallTranscript(state.Observations, state.Options.ContextWindowTokens, modelCallableToolSet(state.Request.ToolSet, state.Request.RestrictActionToTerminalOnly))
	tools := listedToolsFor(state)
	messages := make([]model.ChatCompletionMessage, 0, 4+len(transcript))
	if strings.TrimSpace(parts.sessionSystem.Content) != "" {
		messages = append(messages, chatMessageFromModelMessage(parts.sessionSystem))
	}
	for _, exchangeTurn := range parts.exchangeTurns {
		messages = append(messages, chatMessageFromModelMessage(exchangeTurn))
	}
	conversationLength := len(messages)
	if turnContext := strings.Join(nonEmptyStrings([]string{parts.turnContext, tools.starting}), "\n\n"); turnContext != "" {
		messages = append(messages, runtimeTurn("context", turnContext))
	}
	messages = append(messages, chatMessageFromModelMessage(parts.personMessage))
	turnLength := len(messages)
	messages = append(messages, transcript...)
	markReusablePrefixes(messages, conversationLength, turnLength)
	messages = append(messages, trailingNativeRuntimeMessages(parts.changingText, tools.changes, failureFacts, hasFailureDebt, len(transcript) > 0, closedActionsFor(state).stateText())...)
	return messages
}

// A request writes at no more than four marks. Marking every message spent them all on the
// latest ones, so once an image left the transcript nothing after the system message could be
// read back. OpenAI also looks for earlier prefixes at the last twenty message endings, which
// needs no mark.
func markReusablePrefixes(messages []model.ChatCompletionMessage, conversationLength int, turnLength int) {
	markLatestEndings(messages[:conversationLength], 1)
	markLatestEndings(messages[:turnLength], 1)
	markLatestEndings(messages, 2)
}

func markLatestEndings(messages []model.ChatCompletionMessage, count int) {
	for index := len(messages) - 1; index >= 0 && count > 0; index-- {
		if messages[index].Role == "assistant" {
			continue
		}
		messages[index].EndsReusablePrefix = true
		count--
	}
}

func agentActionMenu(state agentTaskState) actionMenu {
	modelToolSet := modelCallableToolSet(state.Request.ToolSet, state.Request.RestrictActionToTerminalOnly)
	menu := actionMenu{
		canDelegate:    delegationIsAllowed(state.Options),
		canAttachFiles: isToolCallable(state.Request.ToolSet, toolcontract.FileDeliverToolName),
	}
	return menu.offering(modelToolSet)
}

// Gemini's GenerateContentRequest.systemInstruction and the Anthropic Messages
// API's system parameter hold one instruction ahead of every turn, so a system
// message sent after the turns is moved in front of them.
func runtimeTurn(kind string, content string) model.ChatCompletionMessage {
	return model.ChatCompletionMessage{Role: "user", Content: runtimeTurnOpening + kind + "\">\n" + strings.TrimSpace(content) + "\n</runtime>"}
}

const runtimeTurnOpening = "<runtime kind=\""

func IsRuntimeTurn(message model.ChatCompletionMessage) bool {
	return message.Role == "user" && strings.HasPrefix(message.Content, runtimeTurnOpening)
}

func chatMessageFromModelMessage(message model.Message) model.ChatCompletionMessage {
	return model.ChatCompletionMessage{
		Role:    message.Role,
		Content: message.Content,
		Parts:   append([]model.MessagePart{}, message.Parts...),
	}
}

func trailingNativeRuntimeMessages(changingText string, toolChangesText string, failureFacts failureReportFacts, hasFailureDebt bool, hasTranscript bool, closedActionsText string) []model.ChatCompletionMessage {
	sections := []string{}
	if hasTranscript || hasFailureDebt {
		sections = nonEmptyStrings([]string{strings.TrimSpace(changingText)})
	}
	sections = append(sections, nonEmptyStrings([]string{toolChangesText})...)
	if hasFailureDebt {
		sections = append(sections, failureDebtActionContractMessage(failureFacts))
	}
	sections = append(sections, nonEmptyStrings([]string{closedActionsText})...)
	if len(sections) == 0 {
		return nil
	}
	return []model.ChatCompletionMessage{runtimeTurn("state", strings.Join(sections, "\n\n"))}
}

func toolResultImageMessages(observation turnObservation) []model.ChatCompletionMessage {
	imageMessage := toolResultImageContextMessage([]turnObservation{observation})
	if len(imageMessage.Parts) == 0 {
		return nil
	}
	return []model.ChatCompletionMessage{chatMessageFromModelMessage(imageMessage)}
}

// A result the model reads as loose text says nothing about where it came from.
func toolCallTranscript(observations []turnObservation, contextWindowTokens int, toolSet *toolcontract.ToolSet) []model.ChatCompletionMessage {
	transcript := []model.ChatCompletionMessage{}
	firstShowingImages := len(observations) - len(observationsShowingTheirImages(observations, contextWindowTokens))
	for index, observation := range observations {
		transcript = append(transcript, observationTranscript(observation, toolSet)...)
		if index >= firstShowingImages {
			transcript = append(transcript, toolResultImageMessages(observation)...)
		}
	}
	return transcript
}

func observationTranscript(observation turnObservation, toolSet *toolcontract.ToolSet) []model.ChatCompletionMessage {
	toolName := strings.TrimSpace(observation.Tool)
	result := toolResultForTranscript(observation)
	if result == "" {
		return nil
	}
	if observation.Action != "continue" {
		return []model.ChatCompletionMessage{runtimeTurn(observation.Action, result)}
	}
	if toolName == "" {
		return nil
	}
	return []model.ChatCompletionMessage{
		{
			Role:           "assistant",
			Content:        observation.AssistantText,
			Reasoning:      observation.ModelReasoning,
			ReasoningField: observation.ModelReasoningField,
			ToolCalls: []model.ChatCompletionToolCall{{
				ID:       observation.ObservationID,
				Type:     "function",
				Function: replayedToolCall(toolName, observation.ToolInput, toolSet),
			}},
		},
		{
			Role:       "tool",
			ToolCallID: observation.ObservationID,
			Content:    result,
		},
	}
}

// Summary describes the call for a compact ledger; a tool message is the answer itself.
func toolResultForTranscript(observation turnObservation) string {
	if content := strings.TrimSpace(observation.ContentText()); content != "" {
		return content
	}
	return strings.TrimSpace(observation.Summary)
}

func replayedToolCall(toolName string, toolInput json.RawMessage, toolSet *toolcontract.ToolSet) model.ChatCompletionToolCallFunction {
	if isCalledThroughCall(toolSet, toolName) {
		return model.ChatCompletionToolCallFunction{Name: model.CallToolName, Arguments: model.CallArguments(toolName, toolInput)}
	}
	return model.ChatCompletionToolCallFunction{Name: toolName, Arguments: toolCallArguments(toolInput)}
}

func toolCallArguments(toolInput json.RawMessage) string {
	if len(toolInput) == 0 {
		return "{}"
	}
	return string(toolInput)
}

func satisfiedFinishDocument(reply string) turnActionDocument {
	goalSatisfied := true
	return turnActionDocument{
		Action:        "finish",
		Final:         true,
		Message:       reply,
		GoalStatus:    "satisfied",
		GoalSatisfied: &goalSatisfied,
	}
}

func parseNativeAgentActionResponse(response model.ChatCompletionResponse, menu nativeMenu) (agentAction, error) {
	if response.Message.Role != "assistant" {
		return turnActionDocument{}, errors.New("native agent action chat message must be assistant")
	}
	if response.FinishReason == "stop" && len(response.Message.ToolCalls) == 0 && strings.TrimSpace(response.Message.Content) != "" {
		action := satisfiedFinishDocument(strings.TrimSpace(response.Message.Content))
		action.ModelReasoning = response.Message.Reasoning
		action.ModelReasoningField = response.Message.ReasoningField
		return action, nil
	}
	if response.FinishReason != "tool_calls" || len(response.Message.ToolCalls) == 0 {
		return turnActionDocument{}, silentModelActionError(response.FinishReason)
	}
	firstAction, errorValue := nativeAgentActionFromToolCall(response.Message.ToolCalls[0], menu)
	firstAction.AssistantText = firstNonEmptyString(firstAction.AssistantText, strings.TrimSpace(response.Message.Content))
	firstAction.ModelReasoning = response.Message.Reasoning
	firstAction.ModelReasoningField = response.Message.ReasoningField
	if errorValue != nil || !isBatchableAction(firstAction) {
		return firstAction, errorValue
	}
	firstAction.BatchedActions = batchedNativeAgentActions(response.Message.ToolCalls[1:], menu)
	return firstAction, nil
}

func batchedNativeAgentActions(toolCalls []model.ChatCompletionToolCall, menu nativeMenu) []turnActionDocument {
	var actions []turnActionDocument
	for _, toolCall := range toolCalls {
		action, errorValue := nativeAgentActionFromToolCall(toolCall, menu)
		if errorValue != nil || !isBatchableAction(action) {
			return actions
		}
		actions = append(actions, action)
	}
	return actions
}

func isBatchableAction(action turnActionDocument) bool {
	return action.Action == "continue" || isProgressReply(action)
}

func isProgressReply(action turnActionDocument) bool {
	return action.Action == "reply" && !action.ExpectsAnswer
}

type unreadableModelActionError struct {
	reason             string
	silentFinishReason model.StructuredOutputFinishReason
}

func (errorValue unreadableModelActionError) Error() string {
	return errorValue.reason
}

func silentModelActionError(finishReason string) unreadableModelActionError {
	return unreadableModelActionError{
		reason:             fmt.Sprintf("native agent action chat ended with finish reason %q and neither a tool call nor a reply", finishReason),
		silentFinishReason: model.StructuredOutputFinishReason(finishReason),
	}
}

type providerFailedAnswerError struct {
	providerName string
	modelName    string
}

func (failure providerFailedAnswerError) Error() string {
	return fmt.Sprintf("provider %q ended the native agent action chat for model %q with finish reason %q", failure.providerName, failure.modelName, model.StructuredOutputDiagnosticFinishError)
}

func providerFailureOf(response model.ChatCompletionResponse) error {
	if response.FinishReason != string(model.StructuredOutputDiagnosticFinishError) {
		return nil
	}
	return providerFailedAnswerError{
		providerName: firstNonEmptyString(response.UpstreamProvider, response.ProviderName),
		modelName:    response.ModelName,
	}
}

func isUnreadableModelActionError(errorValue error) bool {
	var typedError unreadableModelActionError
	return errors.As(errorValue, &typedError)
}

func nativeAgentActionFromToolCall(toolCall model.ChatCompletionToolCall, menu nativeMenu) (turnActionDocument, error) {
	if strings.TrimSpace(toolCall.ID) == "" {
		return turnActionDocument{}, unreadableModelActionError{reason: "native agent action chat tool call ID is empty"}
	}
	if toolCall.Type != "function" || !menu.offers(toolCall.Function.Name) {
		return turnActionDocument{}, unreadableModelActionError{reason: fmt.Sprintf("native agent action chat returned unknown tool %q", toolCall.Function.Name)}
	}
	if closedReason := menu.closedActions[toolCall.Function.Name]; closedReason != "" {
		return turnActionDocument{}, unreadableModelActionError{reason: closedReason}
	}
	input := json.RawMessage(toolCall.Function.Arguments)
	var inputDocument map[string]json.RawMessage
	if json.Unmarshal(input, &inputDocument) != nil || inputDocument == nil {
		return turnActionDocument{}, unreadableModelActionError{reason: fmt.Sprintf("native agent action tool %q arguments must be an object, and this call sent %s", toolCall.Function.Name, truncateForLedger(string(input), 200))}
	}
	reasoning := ""
	if rawReasoning, hasReasoning := inputDocument[reasoningSlotName]; hasReasoning {
		_ = json.Unmarshal(rawReasoning, &reasoning)
		delete(inputDocument, reasoningSlotName)
	}
	strippedInput, errorValue := json.Marshal(inputDocument)
	if errorValue != nil {
		return turnActionDocument{}, errorValue
	}
	if toolCall.Function.Name == model.CallToolName {
		return calledToolAction(inputDocument, reasoning)
	}
	if !isControlActionName(toolCall.Function.Name) {
		return turnActionDocument{Action: "continue", ToolName: toolCall.Function.Name, ToolInput: strippedInput, AssistantText: strings.TrimSpace(reasoning)}, nil
	}
	inputDocument["action"], _ = json.Marshal(toolCall.Function.Name)
	normalizedInput, errorValue := json.Marshal(inputDocument)
	if errorValue != nil {
		return turnActionDocument{}, errorValue
	}
	action, errorValue := ParseAgentActionResponse(model.StructuredResponse{Content: string(normalizedInput)})
	action.AssistantText = strings.TrimSpace(reasoning)
	return action, errorValue
}

func containsNativeAgentTool(tools []model.ChatCompletionTool, toolName string) bool {
	for _, tool := range tools {
		if tool.Function.Name == toolName {
			return true
		}
	}
	return false
}

func applyToolResult(state agentTaskState, invocation toolcontract.ToolInvocation, result toolcontract.ToolResult) agentTaskState {
	result = normalizeToolFailureResult(invocation.ToolName, result)
	toolInputKey := canonicalToolCallKey(invocation.ToolName, invocation.Input)
	summarized := turnObservation{ToolCallResult: agentcontract.ToolCallResult{Failure: result.Failure}, Tool: invocation.ToolName, Output: result.Output, Attachments: result.Attachments}
	observation := turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{
			ObservationID: nextObservationIDForObservations(state.Observations),
			Failure:       result.Failure,
			Summary:       modelVisibleToolResultSummary(context.Background(), nil, invocation.ToolName, summarized),
		},
		Action:          "continue",
		Tool:            strings.TrimSpace(invocation.ToolName),
		Output:          result.Output,
		ToolInputKey:    toolInputKey,
		RecoveryActions: append([]toolcontract.RecoveryAction{}, result.RecoveryActions...),
	}
	if observation.Failed() {
		observation.AttemptFingerprint = attemptFingerprint(toolInputKey, observation.FailureCode())
	}
	observation.Attachments = observedAttachments(result)
	if !result.Failed() {
		observation.ReplyNotes = append([]string{}, result.ReplyNotes...)
		state.Attachments = appendObservationAttachments(state.Attachments, observation)
	}
	state.Observations = append(state.Observations, observation)
	return state
}

func isToolResultTaskEvent(event agentcontract.TaskEvent) bool {
	_, isToolResult := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventResultSuffix)
	return isToolResult
}

func observationsFromTaskEvents(events []agentcontract.TaskEvent) []turnObservation {
	observations := []turnObservation{}
	for _, event := range events {
		if observation, isReplyReceipt := replyReceiptObservationFromTaskEvent(event); isReplyReceipt {
			observations = append(observations, observation)
			continue
		}
		if !isToolResultTaskEvent(event) {
			continue
		}
		observation, errorValue := decodeTurnObservation([]byte(event.Body))
		if errorValue != nil || strings.TrimSpace(observation.ObservationID) == "" {
			continue
		}
		observation.Tool = toolcontract.CanonicalToolName(observation.Tool)
		observation.ToolInputKey = canonicalizePersistedToolCallKey(observation.ToolInputKey)
		observation.AttemptFingerprint = canonicalizePersistedToolCallKey(observation.AttemptFingerprint)
		observation.RecoveryAttemptKey = canonicalizePersistedToolCallKey(observation.RecoveryAttemptKey)
		if !isApprovalRequiredObservation(observation) {
			observations = append(observations, observation)
		}
	}
	return append(observations, interruptedCallObservations(unansweredToolRequests(events))...)
}

func unansweredToolRequests(events []agentcontract.TaskEvent) map[string]agentcontract.ToolCallRequested {
	unanswered := map[string]agentcontract.ToolCallRequested{}
	for _, event := range events {
		if requestedCall, isRequest := requestedToolCallFromTaskEvent(event); isRequest {
			unanswered[requestedCall.ObservationID] = requestedCall
			continue
		}
		if !isToolResultTaskEvent(event) {
			continue
		}
		delete(unanswered, agentcontract.ToolCallRecordOf[agentcontract.ToolCallResult](event.Body).ObservationID)
	}
	return unanswered
}

func latestUnansweredRequestFor(events []agentcontract.TaskEvent, toolName string, toolInput json.RawMessage) (string, bool) {
	callKey := canonicalToolCallKey(toolName, toolInput)
	latestObservationID, latestIndex := "", 0
	for observationID, requestedCall := range unansweredToolRequests(events) {
		if canonicalToolCallKey(requestedCall.ToolName, requestedCall.Input) != callKey {
			continue
		}
		if index, isValid := observationIndexFromID(observationID); isValid && index > latestIndex {
			latestObservationID, latestIndex = observationID, index
		}
	}
	return latestObservationID, latestObservationID != ""
}

func canonicalizePersistedToolCallKey(toolCallKey string) string {
	toolName, toolInput, hasDelimiter := strings.Cut(toolCallKey, "\x00")
	if !hasDelimiter {
		return toolCallKey
	}
	return toolcontract.CanonicalToolName(toolName) + "\x00" + toolInput
}

func requestedToolCallFromTaskEvent(event agentcontract.TaskEvent) (agentcontract.ToolCallRequested, bool) {
	if _, isToolRequest := agentcontract.ToolTaskEventToolName(event.Name, agentcontract.ToolTaskEventRequestedSuffix); !isToolRequest {
		return agentcontract.ToolCallRequested{}, false
	}
	requestedCall := agentcontract.ToolCallRecordOf[agentcontract.ToolCallRequested](event.Body)
	return requestedCall, strings.TrimSpace(requestedCall.ObservationID) != ""
}

// The intent is written before the call and the result after it, so a request with no
// result is the record of a process that stopped mid-call. Reading only results turns
// that into a call the turn believes never happened, and the obvious next move is to
// do it again.
func interruptedCallObservations(unanswered map[string]agentcontract.ToolCallRequested) []turnObservation {
	observationIDs := make([]string, 0, len(unanswered))
	for observationID := range unanswered {
		observationIDs = append(observationIDs, observationID)
	}
	sort.Strings(observationIDs)
	observations := make([]turnObservation, 0, len(observationIDs))
	for _, observationID := range observationIDs {
		requestedCall := unanswered[observationID]
		observation := newFailureObservation(observationID, "continue", toolcontract.CanonicalToolName(requestedCall.ToolName),
			"This call was started and the runtime stopped before its result was recorded, so whether it took effect is unknown. Check the current state before running it again.",
			toolcontract.FailureUnknown, toolcontract.FailureCodes.OperationFailed, "interrupted")
		observation.ToolInput = append(json.RawMessage{}, requestedCall.Input...)
		observations = append(observations, observation)
	}
	return observations
}

func attachmentsFromObservations(observations []turnObservation) []toolcontract.FileAttachment {
	attachments := []toolcontract.FileAttachment{}
	for _, observation := range observations {
		attachments = appendObservationAttachments(attachments, observation)
	}
	return attachments
}

func successfulToolCallCount(observations []turnObservation) int {
	count := 0
	for _, observation := range observations {
		if isToolCallObservation(observation) && !observation.Failed() {
			count++
		}
	}
	return count
}

func isToolCallObservation(observation turnObservation) bool {
	action := strings.TrimSpace(observation.Action)
	return action == "continue"
}

type legacyTurnObservation struct {
	ObservationID        string                        `json:"observationID"`
	Action               string                        `json:"action"`
	Tool                 string                        `json:"tool,omitempty"`
	Content              string                        `json:"content"`
	Summary              string                        `json:"summary,omitempty"`
	IsError              bool                          `json:"isError"`
	Message              string                        `json:"message,omitempty"`
	ErrorCode            string                        `json:"errorCode,omitempty"`
	FailureStage         string                        `json:"failureStage,omitempty"`
	Retryable            bool                          `json:"retryable,omitempty"`
	SafeRetry            bool                          `json:"safeRetry,omitempty"`
	ToolInputKey         string                        `json:"toolInputKey,omitempty"`
	AttemptFingerprint   string                        `json:"attemptFingerprint,omitempty"`
	RecoveryAttemptKey   string                        `json:"recoveryAttemptKey,omitempty"`
	RecoveryStep         string                        `json:"recoveryStep,omitempty"`
	RecoveryAttemptSpent bool                          `json:"recoveryAttemptSpent,omitempty"`
	RecoveryPacket       *RecoveryPacket               `json:"recoveryPacket,omitempty"`
	Attachments          []toolcontract.FileAttachment `json:"attachments,omitempty"`
	RecoveryActions      []toolcontract.RecoveryAction `json:"recoveryActions,omitempty"`
}

func decodeTurnObservation(document []byte) (turnObservation, error) {
	var observation turnObservation
	if errorValue := json.Unmarshal(document, &observation); errorValue != nil {
		return turnObservation{}, errorValue
	}
	if observation.Output.Content != "" || len(observation.Output.Data) > 0 || observation.Failure != nil {
		return observation, nil
	}
	var legacyObservation legacyTurnObservation
	if errorValue := json.Unmarshal(document, &legacyObservation); errorValue != nil {
		return turnObservation{}, errorValue
	}
	return legacyObservation.toTurnObservation(), nil
}

func (legacyObservation legacyTurnObservation) toTurnObservation() turnObservation {
	action := legacyObservation.Action
	observation := turnObservation{
		ToolCallResult:       agentcontract.ToolCallResult{ObservationID: legacyObservation.ObservationID, Summary: legacyObservation.Summary},
		Action:               action,
		Tool:                 legacyObservation.Tool,
		Output:               toolcontract.ToolOutput{Content: legacyObservation.Content},
		ToolInputKey:         legacyObservation.ToolInputKey,
		AttemptFingerprint:   legacyObservation.AttemptFingerprint,
		RecoveryAttemptKey:   legacyObservation.RecoveryAttemptKey,
		RecoveryStep:         legacyObservation.RecoveryStep,
		RecoveryAttemptSpent: legacyObservation.RecoveryAttemptSpent,
		RecoveryPacket:       legacyObservation.RecoveryPacket,
		Attachments:          append([]toolcontract.FileAttachment{}, legacyObservation.Attachments...),
		RecoveryActions:      append([]toolcontract.RecoveryAction{}, legacyObservation.RecoveryActions...),
	}
	if legacyObservation.IsError {
		observation.Failure = &toolcontract.ToolFailure{
			Kind:            toolcontract.FailureUnknown,
			Code:            toolcontract.CanonicalFailureCode(toolcontract.FailureCode(legacyObservation.ErrorCode)),
			Stage:           strings.TrimSpace(legacyObservation.FailureStage),
			UserSafeSummary: firstNonEmptyString(strings.TrimSpace(legacyObservation.Message), strings.TrimSpace(legacyObservation.Content)),
			Retryable:       legacyObservation.Retryable,
			SafeRetry:       legacyObservation.SafeRetry,
		}
	}
	return observation
}

func shouldExposeFinishAction(state agentTaskState) bool {
	if completionGateHasRefusedEnough(state.Observations) {
		return true
	}
	if finishWasRejectedWithoutAnyToolEvidence(state.Observations) {
		return false
	}
	return !finishKeepsBeingRefusedWithNothingDoneBetween(state.Observations)
}
