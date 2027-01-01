package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/yeomyeonggeori/bluecollar/iterationcost"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type AgentTurnRunner struct {
	iterationCostObserver  *IterationCostObserver
	modelInUse             string
	promptTokensInUse      int64
	taskRunService         taskstate.TaskRunStore
	taskStepService        taskstate.TaskStepStore
	taskArtifactService    taskstate.TaskArtifactStore
	languageModel          model.LanguageModelProvider
	languageModelTaskLevel TaskLevel
	recoveryLanguageModel  model.LanguageModelProvider
	toolResultSpillStore   ToolResultSpillStore
	toolResultImageSource  ToolResultImageSource
	decisionModel          model.DecisionModel
	expectedChanges        *sync.Map
	options                TurnOptions
}

type TaskLevelLanguageModelResolver func(TaskLevel) model.LanguageModelProvider

type toolCallActionOutcome struct {
	Result            AgentTurnResult
	ShouldReturn      bool
	WasHandled        bool
	CanYieldToElapsed bool
}

func NewAgentTurnRunner(taskRunService taskstate.TaskRunStore, taskStepService taskstate.TaskStepStore, taskArtifactService taskstate.TaskArtifactStore, languageModel model.LanguageModelProvider, options TurnOptions) *AgentTurnRunner {
	return NewAgentTurnRunnerWithRecoveryModel(taskRunService, taskStepService, taskArtifactService, languageModel, languageModel, options)
}

func NewAgentTurnRunnerWithRecoveryModel(taskRunService taskstate.TaskRunStore, taskStepService taskstate.TaskStepStore, taskArtifactService taskstate.TaskArtifactStore, languageModel model.LanguageModelProvider, recoveryLanguageModel model.LanguageModelProvider, options TurnOptions) *AgentTurnRunner {
	if taskArtifactService == nil {
		taskArtifactService = taskstate.NewTaskArtifactService()
	}
	if recoveryLanguageModel == nil {
		recoveryLanguageModel = languageModel
	}
	normalizedOptions := normalizeTurnOptions(options)
	return &AgentTurnRunner{
		iterationCostObserver:  NewIterationCostObserver(),
		taskRunService:         taskRunService,
		taskStepService:        taskStepService,
		taskArtifactService:    taskArtifactService,
		languageModel:          languageModel,
		languageModelTaskLevel: normalizedOptions.TaskLevel,
		recoveryLanguageModel:  recoveryLanguageModel,
		options:                normalizedOptions,
		expectedChanges:        &sync.Map{},
	}
}

func (agentTurnRunner *AgentTurnRunner) UseToolResultSpillStore(toolResultSpillStore ToolResultSpillStore) {
	agentTurnRunner.toolResultSpillStore = toolResultSpillStore
}

func (agentTurnRunner *AgentTurnRunner) UseToolResultImageSource(toolResultImageSource ToolResultImageSource) {
	agentTurnRunner.toolResultImageSource = toolResultImageSource
}

func (agentTurnRunner *AgentTurnRunner) UseDecisionModel(decisionModel model.DecisionModel) {
	agentTurnRunner.decisionModel = decisionModel
}

func (agentTurnRunner *AgentTurnRunner) llmCallObserverForTaskRun(taskRunID string) llmCallObserver {
	return func(record llmCallRecord) {
		agentTurnRunner.taskRunService.AppendLLMCall(taskRunID, record)
		agentTurnRunner.noteModelInUse(record.Model)
		if record.SchemaName == agentActionSchemaName {
			agentTurnRunner.noteContextInUse(record.PromptTokens)
		}
	}
}

func (agentTurnRunner *AgentTurnRunner) UseIterationCostObserver(observer *IterationCostObserver) {
	if observer == nil {
		return
	}
	agentTurnRunner.iterationCostObserver = observer
}

func (agentTurnRunner *AgentTurnRunner) noteModelInUse(modelName string) {
	if strings.TrimSpace(modelName) == "" {
		return
	}
	agentTurnRunner.modelInUse = modelName
}

func (agentTurnRunner *AgentTurnRunner) noteContextInUse(promptTokens int64) {
	if promptTokens <= 0 {
		return
	}
	agentTurnRunner.promptTokensInUse = promptTokens
}

func (agentTurnRunner *AgentTurnRunner) toolResultLimit() int {
	conversationBudgetTokens := compactionTriggerTokenThreshold(agentTurnRunner.options.ContextWindowTokens)
	shareOfOneObservation := conversationBudgetTokens * charactersPerToken / maxProgressObservations
	if agentTurnRunner.options.ContextWindowTokens <= 0 {
		return max(shareOfOneObservation, maxSummaryTextLength)
	}
	remainingCharacters := (int64(agentTurnRunner.options.ContextWindowTokens) - agentTurnRunner.promptTokensInUse) * charactersPerToken
	return max(min(int(remainingCharacters), shareOfOneObservation), maxSummaryTextLength)
}

func (agentTurnRunner *AgentTurnRunner) recordIterationCost(startedAt time.Time) {
	agentTurnRunner.iterationCostObserver.Record(agentTurnRunner.modelInUse, time.Since(startedAt))
}

func normalizeTurnOptions(options TurnOptions) TurnOptions {
	taskLevelProfile := TaskLevelProfileForLevel(options.TaskLevel)
	if options.TaskLevel == "" {
		options.TaskLevel = taskLevelProfile.TaskLevel
	}
	if options.MaxIterationCount <= 0 {
		options.MaxIterationCount = taskLevelProfile.MaxIterationCount
	}
	if options.MaxToolCallCount < 0 {
		options.MaxToolCallCount = 0
	}
	if options.MaxToolCallCount == 0 {
		options.MaxToolCallCount = taskLevelProfile.MaxToolCallCount
	}
	if options.MaxElapsedSecond <= 0 {
		options.MaxElapsedSecond = int(taskLevelProfile.Duration.Seconds())
		options.ElapsedBudgetSource = ElapsedBudgetFromLevel
	} else if options.ElapsedBudgetSource == "" {
		options.ElapsedBudgetSource = ElapsedBudgetFromCaller
	}
	if recoveryBudgetIsUnset(options.RecoveryBudget) {
		options.RecoveryBudget = defaultRecoveryBudget()
	} else {
		options.RecoveryBudget = normalizeRecoveryBudget(options.RecoveryBudget)
	}
	if options.RecoveryAttemptLimit <= 0 {
		options.RecoveryAttemptLimit = recoveryToolBudgetTotal(options.RecoveryBudget)
	}
	return options
}

func requestReducedToCallableTools(request AgentTurnRequest) AgentTurnRequest {
	request.OutcomeContract = contractReducedToCallableTools(request.ToolSet, request.OutcomeContract)
	request.ActiveGoal.OutcomeContract = contractReducedToCallableTools(request.ToolSet, request.ActiveGoal.OutcomeContract)
	return request
}

func (agentTurnRunner *AgentTurnRunner) RunTurn(ctx context.Context, request AgentTurnRequest) (AgentTurnResult, error) {
	if agentTurnRunner.languageModel == nil {
		return AgentTurnResult{}, errors.New("language model provider is not configured")
	}
	request = requestReducedToCallableTools(request)

	turnContext := ContextAskedByTheRequester(ctx, request)
	if request.TurnStartedAt.IsZero() {
		request.TurnStartedAt = time.Now().Add(-2 * time.Second)
	}
	if request.EffortStartedAt.IsZero() {
		request.EffortStartedAt = time.Now()
	}
	request.ResponseLanguage = ResolveResponseLanguage(request.ResponseLanguage)
	request, _ = applyToolRequest(request, requestToolsArguments{
		ToolNames:  request.PinnedToolNames,
		SkillNames: request.PinnedSkillNames,
	})

	taskRun := agentTurnRunner.taskRunForRequest(request)
	if request.TaskRunChosen != nil {
		request.TaskRunChosen(taskRun.TaskRunID)
	}
	isPausedTaskResume := taskRun.Status.IsAwaitingAnAnswer()
	if request.TurnAnchorClamped {
		agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentTurnAnchorClamped, marshalEventBody(map[string]any{
			"phase":                       "execution",
			"originalTurnStartedAtUnixMs": request.OriginalTurnStartedAt.UnixMilli(),
			"clampedTurnStartedAtUnixMs":  request.TurnStartedAt.UnixMilli(),
			"nowUnixMs":                   time.Now().UnixMilli(),
		}))
	}
	agentTurnRunner.appendTaskSourceEvent(taskRun.TaskRunID, request.SourceReference)
	agentTurnRunner.appendConversationBudgetEvent(taskRun.TaskRunID, agentTurnRunner.options.ContextWindowTokens)
	observeRecord := agentTurnRunner.llmCallObserverForTaskRun(taskRun.TaskRunID)
	agentTurnRunner.languageModel = observeLanguageModel(agentTurnRunner.languageModel, observeRecord)
	if agentTurnRunner.recoveryLanguageModel == nil {
		agentTurnRunner.recoveryLanguageModel = agentTurnRunner.languageModel
	} else {
		agentTurnRunner.recoveryLanguageModel = observeLanguageModel(agentTurnRunner.recoveryLanguageModel, observeRecord)
	}
	turnContext = agentcontract.WithLLMCallObserver(turnContext, observeRecord)
	taskContext, taskCancel := context.WithCancel(turnContext)
	defer taskCancel()
	thread := agentTurnRunner.readerOfThread(taskRun.TaskRunID)
	request = thread.withMessagesAlreadyRead(request)
	agentTurnRunner.beginExpectedChanges(taskContext, taskRun.TaskRunID, request)
	defer agentTurnRunner.forgetExpectedChanges(taskRun.TaskRunID)
	unregisterTaskCancel := agentTurnRunner.taskRunService.RegisterTaskRunCancel(taskRun.TaskRunID, taskCancel)
	defer unregisterTaskCancel()
	runningTaskRun, errorValue := agentTurnRunner.taskRunService.AdvanceTaskRun(taskRun.TaskRunID, "assistant")
	if errorValue != nil {
		return agentTurnRunner.failLaunchStep(turnContext, taskRun, request, "start_attempt", errorValue), nil
	}
	taskRun = runningTaskRun
	workContext, cancelWork := agentTurnRunner.currentEffortContext(taskContext, request.EffortStartedAt)
	defer func() {
		cancelWork()
	}()
	refreshWorkContext := func() {
		cancelWork()
		workContext, cancelWork = agentTurnRunner.currentEffortContext(taskContext, request.EffortStartedAt)
	}
	agentTurnRunner.appendInstructionEvent(taskRun.TaskRunID, request)

	state, errorValue := agentTaskStateForTurn(workContext, request, agentTurnRunner.options, taskRun, agentTurnRunner.taskRunService.ListTaskEvent(taskRun.TaskRunID), isPausedTaskResume)
	if errorValue != nil {
		return agentTurnRunner.failLaunchStep(turnContext, taskRun, request, "restore_state", errorValue), nil
	}
	agentTurnRunner.bringBackImagesTheTurnAlreadyRead(workContext, taskRun.TaskRunID, state.Observations, imageWindowFor(agentTurnRunner.options.ContextWindowTokens, request.InputParts))
	successfulToolCalls := map[string]turnObservation{}
	agentTurnRunner.recordCarriedOutCalls(workContext, taskRun.TaskRunID, request, &state, successfulToolCalls)
	limitPressureWarnings := map[string]bool{}
	warningsRetiredByGrant := false
	progressTracker := newActionProgressTracker(state.Observations)
	noProgressStopEvaluation := func() (actionProgressEvaluation, bool) {
		progressEvaluation := progressTracker.evaluate(state.Observations)
		if progressEvaluation.HasProgress {
			return progressEvaluation, false
		}
		return progressEvaluation, progressEvaluation.shouldStop()
	}
	stopForNoProgress := func(stepID string) (AgentTurnResult, bool) {
		progressEvaluation, shouldStop := noProgressStopEvaluation()
		if !shouldStop {
			return AgentTurnResult{}, false
		}
		recoveryAllowance := evaluateRecoveryAllowance(state.Observations, agentTurnRunner.options.RecoveryBudget)
		if agentTurnRunner.continueStalledRecoveryIfAllowed(taskRun.TaskRunID, &state, &progressTracker, recoveryAllowance) {
			return AgentTurnResult{}, false
		}
		if agentTurnRunner.steerStalledTurnTowardNextTool(taskRun.TaskRunID, &state, &progressTracker) {
			return AgentTurnResult{}, false
		}
		if agentTurnRunner.steerStalledTurnTowardExit(taskRun.TaskRunID, &state, &progressTracker) {
			return AgentTurnResult{}, false
		}
		reason := "stopped after repeated model actions without workspace, tool, artifact, attachment, or new failure progress, including after stall guidance"
		if agentTurnRunner.shouldPauseForStalledRecovery(taskRun.TaskRunID, state.Observations) {
			if result, isPaused := agentTurnRunner.pauseTurnForStall(workContext, taskRun.TaskRunID, stepID, request, reason, progressEvaluation, recoveryAllowance, state); isPaused {
				return result, true
			}
		}
		if result, isCompleted := agentTurnRunner.completeAtStop(workContext, taskRun.TaskRunID, request, &state); isCompleted {
			return result, true
		}
		result, isBlocked := agentTurnRunner.blockTurnForStall(workContext, taskRun.TaskRunID, stepID, request, reason, progressEvaluation, recoveryAllowance, state)
		return result, isBlocked
	}
	iterationStartedAt := time.Now()
	iterationSpentModelCall := false
	consecutiveUnreadableActionCount := 0
	for iteration := 1; ; iteration++ {
		if iteration > 1 {
			if iterationSpentModelCall {
				agentTurnRunner.recordIterationCost(iterationStartedAt)
				budgetBeforeRefresh := agentTurnRunner.options.MaxElapsedSecond
				agentTurnRunner.refreshElapsedBudget(state.budgetTaskLevel())
				if agentTurnRunner.options.MaxElapsedSecond > budgetBeforeRefresh {
					refreshWorkContext()
				}
			}
			iterationStartedAt = time.Now()
			iterationSpentModelCall = false
		}
		if cancelledResult, isCancelled := agentTurnRunner.cancelledTaskResult(taskRun.TaskRunID, state.Attachments); isCancelled {
			return cancelledResult, nil
		}
		if ctx.Err() != nil {
			return agentTurnRunner.abandonedTurnResult(taskContext, taskRun.TaskRunID, request, ctx.Err(), "the turn's caller context ended before the agent could act: "+errorString(ctx.Err()), state.Attachments), nil
		}
		if result, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration-1); isElapsed {
			return result, errorValue
		}
		if iteration > agentTurnRunner.options.MaxIterationCount && !agentTurnRunner.extendBudgetOneLevelOnce(taskRun.TaskRunID, &state, stepWall) {
			result, errorValue := agentTurnRunner.completeOrStopForLimit(workContext, taskRun.TaskRunID, request, "max_iterations", &state, iteration-1)
			if result.TaskRun.Status != agentcontract.TaskStatusCompleted {
				if elapsedResult, isElapsed, elapsedError := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration-1); isElapsed {
					return elapsedResult, elapsedError
				}
			}
			return result, errorValue
		}
		var hasReadMore bool
		if request, hasReadMore = thread.readInto(&state, request); hasReadMore {
			dropPendingBatchedActions(&state, batchStoppedByNewMessage, agentTurnRunner.toolResultLimit())
			agentTurnRunner.beginExpectedChanges(taskContext, taskRun.TaskRunID, request)
		}
		state.IterationCount = iteration - 1
		if state.didExtendBudgetOneLevel() && !warningsRetiredByGrant {
			warningsRetiredByGrant = true
			refreshWorkContext()
			limitPressureWarnings = map[string]bool{}
			grantedBudget := grantedBudgetObservation(state.Observations, agentTurnRunner.options)
			state.Observations = append(state.Observations, grantedBudget)
			agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentBudgetUpdateSent, marshalEventBody(grantedBudget))
		}
		if warning := agentTurnRunner.nextLimitPressureWarning(state, iteration-1, state.ToolCallCount, agentTurnRunner.turnElapsed(taskContext, request.EffortStartedAt), len(state.Observations)+1, limitPressureWarnings); warning != nil {
			if warning.Observation != nil {
				state.Observations = append(state.Observations, *warning.Observation)
			}
			dropPendingBatchedActions(&state, batchStoppedByLimitPressure, agentTurnRunner.toolResultLimit())
			agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentLimitPressure, marshalEventBody(warning.EventBody))
			limitPressureWarnings[warning.Stage] = true
		}
		stepID := fmt.Sprintf("%s:turn-%03d", taskRun.TaskRunID, iteration)
		agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusRunning, "agent turn iteration", "")

		if workContext.Err() != nil {
			if workClockRanOut(workContext, taskContext) {
				return agentTurnRunner.stopAtElapsedLimit(taskContext, taskRun.TaskRunID, request, &state, iteration-1)
			}
			return agentTurnRunner.abandonedTurnResult(taskContext, taskRun.TaskRunID, request, workContext.Err(), "the turn's work context ended before the agent could act: "+errorString(workContext.Err()), state.Attachments), nil
		}
		iterationRequest := agentTurnRunner.requestForStep(workContext, request, &state)
		state.ShouldRestrictNextActionToTerminal = false
		agentTurnRunner.recordStepWorkingSet(taskRun.TaskRunID, iteration, iterationRequest, state)
		actionDocument, isBatched := takeBatchedAction(&state)
		iterationSpentModelCall = !isBatched
		var actionError error
		if !isBatched {
			thinkingContext, stopThinking := thread.interruptedByAMessage(workContext)
			actionDocument, actionError = agentTurnRunner.nextAction(thinkingContext, taskRun.TaskRunID, iterationRequest, state)
			wasInterrupted := errors.Is(context.Cause(thinkingContext), errThePersonWrote)
			stopThinking()
			if wasInterrupted {
				iterationSpentModelCall = false
				iteration--
				continue
			}
		}
		if actionError != nil && isUnreadableModelActionError(actionError) {
			state.Observations = append(state.Observations, unreadableActionObservation(state.Observations, actionError))
			agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentUnreadableAction, marshalEventBody(map[string]string{"reason": actionError.Error()}))
			consecutiveUnreadableActionCount++
			if consecutiveUnreadableActionCount < maximumConsecutiveUnreadableActionCount {
				continue
			}
			actionError = fmt.Errorf("the model answered without a readable action %d times in a row, last: %w", consecutiveUnreadableActionCount, actionError)
		}
		if actionError == nil {
			consecutiveUnreadableActionCount = 0
		}
		if actionError != nil {
			agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusFailed, "agent turn iteration", actionError.Error())
			if errors.Is(actionError, context.Canceled) {
				return agentTurnRunner.abandonedTurnResult(taskContext, taskRun.TaskRunID, request, actionError, "the model call was cancelled: "+actionError.Error(), state.Attachments), nil
			}
			if errors.Is(actionError, context.DeadlineExceeded) {
				if ctx.Err() != nil {
					return agentTurnRunner.abandonedTurnResult(taskContext, taskRun.TaskRunID, request, ctx.Err(), "the turn's caller context ended while the model was answering: "+actionError.Error(), state.Attachments), nil
				}
				if result, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration-1); isElapsed {
					return result, errorValue
				}
				refreshWorkContext()
				continue
			}
			return agentTurnRunner.finalizeIfSatisfiedOrFail(taskContext, request, "llm action failed: "+actionError.Error(), &state, iteration)
		}

		if message := strings.TrimSpace(actionDocument.Message); message != "" {
			state.LastModelMessage = message
		}

		if !executionStateIsEmpty(actionDocument.ExecutionStateUpdate) {
			state.ExecutionState = normalizeExecutionState(actionDocument.ExecutionStateUpdate)
			agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentExecutionState, marshalEventBody(state.ExecutionState))
		}
		agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentAction, marshalEventBody(actionDocument))
		switch strings.TrimSpace(actionDocument.Action) {
		case "delegate":
			observation := agentTurnRunner.runDelegatedTurn(workContext, taskRun.TaskRunID, &state, actionDocument)
			agentTurnRunner.recordToolObservation(workContext, taskRun.TaskRunID, &state, actionDocument, successfulToolCalls, observation, "")
			agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusCompleted, "delegate", observation.ContentText())
			continue
		case "reply":
			if result, shouldReturn := agentTurnRunner.handleReplyAction(workContext, taskRun.TaskRunID, stepID, iterationRequest, &state, successfulToolCalls, actionDocument); shouldReturn {
				return result, nil
			}
			if len(actionDocument.BatchedActions) > 0 {
				rememberBatchedActions(&state, actionDocument, iterationRequest.ToolSet.ListToolNames(), iterationRequest.ToolExposure, agentTurnRunner.toolResultLimit())
				continue
			}
			if result, shouldStop := stopForNoProgress(stepID); shouldStop {
				if elapsedResult, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration); isElapsed {
					return elapsedResult, errorValue
				}
				return result, nil
			}
			continue
		case "finish":
			if !agentTurnRunner.deliverFinishAttachments(workContext, taskRun.TaskRunID, iterationRequest, &state, successfulToolCalls, actionDocument) {
				agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusFailed, "reply", lastObservationText(state.Observations))
				if result, shouldStop := stopForNoProgress(stepID); shouldStop {
					if elapsedResult, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration); isElapsed {
						return elapsedResult, errorValue
					}
					return result, nil
				}
				continue
			}
			completionGateResult := agentTurnRunner.judgeFinish(workContext, taskRun.TaskRunID, request, state, actionDocument)
			agentTurnRunner.appendValidityReview(taskRun.TaskRunID, "finish", completionGateResult.ValidityState)
			if len(thread.unread()) > 0 {
				state.Observations = append(state.Observations, unsentReplyObservation(state.Observations, finishActionMessage(actionDocument)))
				continue
			}
			if !completionGateResult.IsSatisfied {
				if candidateReply := finishActionMessage(actionDocument); canDeliverBestEffortOnUnmetChanges(workContext, completionGateResult, candidateReply) {
					agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentCompletionStateBestEffort, marshalEventBody(map[string]string{"reason": completionGateResult.Message}))
					result := agentTurnRunner.completeTaskRunBestEffort(workContext, taskRun.TaskRunID, stepID, "finish", request, state.Observations, completionGateResult, candidateReply)
					return result, nil
				}
				observation := completionGateObservation(len(state.Observations)+1, completionGateResult, state.Request.ToolSet, state.Observations)
				observation = withCompletionGateRecoveryPacket(observation, completionGateResult)
				state.Observations = append(state.Observations, observation)
				agentTurnRunner.appendEvent(taskRun.TaskRunID, completionGateEventName(observation), marshalEventBody(observation))
				if observation.Action == "evidence_missing" {
					agentTurnRunner.appendEvent(taskRun.TaskRunID, agentcontract.TaskEventAgentCompletionRequired, marshalEventBody(observation))
				}
				agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusCompleted, observation.Action, observation.ContentText())
				if result, shouldStop := stopForNoProgress(stepID); shouldStop {
					if elapsedResult, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration); isElapsed {
						return elapsedResult, errorValue
					}
					return result, nil
				}
				continue
			}
			reply := finishActionMessage(actionDocument)
			if reply == "" {
				agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusFailed, "finish", "empty final reply message")
				return agentTurnRunner.finalizeIfSatisfiedOrFail(taskContext, request, "empty final reply message", &state, iteration)
			}
			reply, carried := agentTurnRunner.replyForFinish(workContext, taskRun.TaskRunID, request, &state, completionGateResult, reply)
			reply = agentTurnRunner.prepareFinishMessageForPlatform(workContext, request, reply)
			if cancelledResult, isCancelled := agentTurnRunner.cancelledTaskResult(taskRun.TaskRunID, state.Attachments); isCancelled {
				return cancelledResult, nil
			}
			if result, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration); isElapsed {
				return result, errorValue
			}
			agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusCompleted, "finish", reply)
			return agentTurnRunner.turnResultFor(completionGateResult, taskRun.TaskRunID, reply, carried, state.Observations), nil
		case "continue":
			outcome := agentTurnRunner.handleToolCallAction(workContext, taskContext, taskRun.TaskRunID, stepID, iteration, iterationRequest, &state, actionDocument, successfulToolCalls, stopForNoProgress)
			if outcome.ShouldReturn {
				if outcome.CanYieldToElapsed {
					if result, isElapsed, errorValue := agentTurnRunner.stopForElapsedLimitIfReached(taskContext, taskRun.TaskRunID, request, &state, iteration); isElapsed {
						return result, errorValue
					}
				}
				return outcome.Result, nil
			}
			rememberBatchedActions(&state, actionDocument, iterationRequest.ToolSet.ListToolNames(), iterationRequest.ToolExposure, agentTurnRunner.toolResultLimit())
			if outcome.WasHandled {
				continue
			}
		case "fail":
			if shouldAskBeforeFailing(state) {
				agentTurnRunner.askBeforeFailing(taskRun.TaskRunID, stepID, &state)
				continue
			}
			if strings.TrimSpace(actionDocument.Message) != "" {
				if result, handled, _ := agentTurnRunner.failTerminalNoToolsFailure(taskRun.TaskRunID, stepID, request, &state, actionDocument); handled {
					return result, nil
				}
			}
			reason := firstNonEmptyString(actionDocument.Reason, "agent reported failure")
			agentTurnRunner.saveStep(taskRun.TaskRunID, stepID, agentcontract.TaskStatusFailed, "fail", reason)
			return agentTurnRunner.finalizeIfSatisfiedOrFail(taskContext, request, reason, &state, iteration)
		}
	}
}

func (agentTurnRunner *AgentTurnRunner) handleToolCallAction(ctx context.Context, taskContext context.Context, taskRunID string, stepID string, iteration int, request AgentTurnRequest, state *agentTaskState, actionDocument turnActionDocument, successfulToolCalls map[string]turnObservation, stopForNoProgress func(string) (AgentTurnResult, bool)) toolCallActionOutcome {
	isDescribed := toolAvailableForAction(request.ToolSet, actionDocument.ToolName)
	request.ToolSet = request.ToolSet.WithAdditionalAllowedToolNames([]string{actionDocument.ToolName})
	if !isDescribed {
		if outcome := agentTurnRunner.describeToolCalledUnseen(taskRunID, stepID, request, state, actionDocument, stopForNoProgress); outcome.WasHandled {
			return outcome
		}
	}
	effortContext, cancelEffort := agentTurnRunner.currentEffortContext(ctx, request.EffortStartedAt)
	defer cancelEffort()
	invocationContext, cancelInvocation := agentTurnRunner.toolInvocationContext(taskContext, effortContext, request, actionDocument.ToolName)
	defer cancelInvocation()
	if outcome := agentTurnRunner.rejectMalformedToolCall(taskRunID, stepID, request, state, actionDocument, stopForNoProgress); outcome.WasHandled {
		return outcome
	}
	if outcome := agentTurnRunner.rejectRepeatedToolCall(taskRunID, stepID, state, actionDocument, successfulToolCalls, stopForNoProgress); outcome.WasHandled {
		return outcome
	}
	recoveryStep, outcome := agentTurnRunner.prepareRecoveryAttempt(ctx, taskRunID, stepID, request, state, actionDocument, stopForNoProgress)
	if outcome.WasHandled {
		return outcome
	}
	if outcome := agentTurnRunner.rejectUnavailableToolCall(taskRunID, stepID, request, state, actionDocument, stopForNoProgress); outcome.WasHandled {
		return outcome
	}
	agentTurnRunner.notePlanMissingBeforeStateChange(taskRunID, request, state, actionDocument)
	state.ToolCallCount++
	if state.ToolCallCount > maxToolCallCountWithRecovery(agentTurnRunner.options, state.Observations) && !agentTurnRunner.extendBudgetOneLevelOnce(taskRunID, state, toolCallWall) {
		result, _ := agentTurnRunner.completeOrStopForLimit(ctx, taskRunID, request, "max_tool_calls", state, iteration)
		agentTurnRunner.saveStep(taskRunID, stepID, agentcontract.TaskStatusBlocked, "limit stop", "max_tool_calls")
		return toolCallActionOutcome{Result: result, ShouldReturn: true, WasHandled: true, CanYieldToElapsed: result.TaskRun.Status != agentcontract.TaskStatusCompleted}
	}
	observationID := nextObservationIDForObservations(state.Observations)
	observation := agentTurnRunner.invokeTool(invocationContext, request.ToolSet, taskRunID, observationID, actionDocument.ToolName, actionDocument.ToolInput, request.WorkspaceRootPath, request.TurnStartedAt, request.ResponseLanguage, actionDocument.AssistantText, actionDocument.ModelReasoning, actionDocument.ModelReasoningField)
	if cancelledResult, isCancelled := agentTurnRunner.cancelledTaskResult(taskRunID, state.Attachments); isCancelled {
		return toolCallActionOutcome{Result: cancelledResult, ShouldReturn: true, WasHandled: true}
	}
	if isApprovalRequiredObservation(observation) {
		if pausedResult, isPaused := agentTurnRunner.pausedTaskResult(taskRunID, observation, state.Attachments); isPaused {
			agentTurnRunner.saveStep(taskRunID, stepID, pausedResult.TaskRun.Status, "approval "+actionDocument.ToolName, observation.ContentText())
			return toolCallActionOutcome{Result: pausedResult, ShouldReturn: true, WasHandled: true}
		}
	}
	agentTurnRunner.recordToolObservation(ctx, taskRunID, state, actionDocument, successfulToolCalls, observation, recoveryStep)
	agentTurnRunner.applyPlanObservation(taskRunID, state, observation)
	updateCompletionIntent(state, actionDocument, observation)
	if pausedResult, isPaused := agentTurnRunner.pausedTaskResult(taskRunID, observation, state.Attachments); isPaused {
		agentTurnRunner.saveStep(taskRunID, stepID, pausedResult.TaskRun.Status, "continue "+actionDocument.ToolName, observation.ContentText())
		return toolCallActionOutcome{Result: pausedResult, ShouldReturn: true, WasHandled: true}
	}
	agentTurnRunner.saveStep(taskRunID, stepID, agentcontract.TaskStatusCompleted, "continue "+actionDocument.ToolName, observation.ContentText())
	if !observation.Failed() && observation.RepeatsObservationID != "" && hasPendingObservedSuggestedNextTool(state.Observations) {
		result, shouldStop := stopForNoProgress(stepID)
		return noProgressToolCallActionOutcome(result, shouldStop)
	}
	return toolCallActionOutcome{WasHandled: true}
}

func noProgressToolCallActionOutcome(result AgentTurnResult, shouldStop bool) toolCallActionOutcome {
	return toolCallActionOutcome{
		Result:            result,
		ShouldReturn:      shouldStop,
		WasHandled:        true,
		CanYieldToElapsed: shouldStop,
	}
}

func updateCompletionIntent(state *agentTaskState, actionDocument turnActionDocument, observation turnObservation) {
	state.CompletionIntentToolName = ""
	if observation.Failed() || actionDocument.GoalSatisfied == nil || !*actionDocument.GoalSatisfied || actionDocument.HasRemainingWork {
		return
	}
	state.CompletionIntentToolName = observation.Tool
}

func appliedSteerEventIDsFromTaskEvents(taskEvents []agentcontract.TaskEvent) map[string]bool {
	eventIDs := map[string]bool{}
	for _, taskEvent := range taskEvents {
		if taskEvent.Name != agentcontract.TaskEventTaskSteerApplied {
			continue
		}
		var document struct {
			SourceEventID string `json:"sourceEventID"`
		}
		if json.Unmarshal([]byte(taskEvent.Body), &document) == nil && strings.TrimSpace(document.SourceEventID) != "" {
			eventIDs[strings.TrimSpace(document.SourceEventID)] = true
		}
	}
	return eventIDs
}

func (agentTurnRunner *AgentTurnRunner) taskRunForRequest(request AgentTurnRequest) agentcontract.TaskRun {
	if taskRunID := strings.TrimSpace(request.ExistingTaskRunID); taskRunID != "" {
		if taskRun, isFound := agentTurnRunner.taskRunService.FindTaskRun(taskRunID); isFound {
			return taskRun
		}
	}
	return agentTurnRunner.taskRunService.CreateTaskRunWithOrigin(request.RequesterPersonID, taskstate.TaskRunOrigin{
		ConversationID: request.ConversationID,
		ReplyTargetID:  request.OriginReplyTargetID,
		IsThread:       request.OriginIsThread,
	}, request.Prompt)
}

// The window comes from the endpoint, and one that will not name it leaves every fitting decision
// derived from a default an order of magnitude smaller.
func (agentTurnRunner *AgentTurnRunner) appendConversationBudgetEvent(taskRunID string, contextWindowTokens int) {
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentConversationBudget, marshalEventBody(map[string]any{
		"contextWindowTokens":        contextWindowTokens,
		"windowWasDeclared":          contextWindowTokens > 0,
		"compactionTriggerTokens":    compactionTriggerTokenThreshold(contextWindowTokens),
		"observationShareCharacters": compactionTriggerTokenThreshold(contextWindowTokens) * charactersPerToken / maxProgressObservations,
	}))
}

func (agentTurnRunner *AgentTurnRunner) appendTaskSourceEvent(taskRunID string, sourceReference string) {
	trimmedSourceReference := strings.TrimSpace(sourceReference)
	if trimmedSourceReference == "" {
		return
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentTaskSource, marshalEventBody(map[string]string{
		"sourceReference": trimmedSourceReference,
	}))
}

func (agentTurnRunner *AgentTurnRunner) nextAction(ctx context.Context, taskRunID string, iterationRequest AgentTurnRequest, state agentTaskState) (turnActionDocument, error) {
	actionState := agentTurnRunner.actionStateForIteration(iterationRequest, state)
	actionState = agentTurnRunner.promptStateForAction(ctx, taskRunID, actionState)
	return agentTurnRunner.decideActionPatiently(ctx, taskRunID, actionState)
}

func (agentTurnRunner *AgentTurnRunner) recordStepWorkingSet(taskRunID string, iteration int, iterationRequest AgentTurnRequest, state agentTaskState) {
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentStepWorkingSet, marshalEventBody(map[string]any{
		"step":              iteration,
		"exposure":          iterationRequest.ToolExposure,
		"startingToolNames": state.StartingToolNames,
	}))
}

func (agentTurnRunner *AgentTurnRunner) actionStateForIteration(iterationRequest AgentTurnRequest, state agentTaskState) agentTaskState {
	return agentTaskState{
		Request:           iterationRequest,
		Options:           agentTurnRunner.options,
		Observations:      append([]turnObservation{}, state.Observations...),
		ExecutionState:    state.ExecutionState,
		ContextSummary:    state.ContextSummary,
		SystemInstruction: state.SystemInstruction,
		StartingToolNames: state.StartingToolNames,
	}
}

func (agentTurnRunner *AgentTurnRunner) decideActionPatiently(ctx context.Context, taskRunID string, state agentTaskState) (turnActionDocument, error) {
	patience, isMeasured := iterationcost.ModelCallPatience(agentTurnRunner.iterationCostObserver.CostOfModelInUse())
	if !isMeasured {
		return DecideAgentAction(ctx, agentTurnRunner.languageModel, state)
	}
	callContext, cancelCall := context.WithTimeout(ctx, patience)
	actionDocument, errorValue := DecideAgentAction(callContext, agentTurnRunner.languageModel, state)
	wasCut := errors.Is(callContext.Err(), context.DeadlineExceeded) && ctx.Err() == nil
	cancelCall()
	if errorValue == nil || !wasCut {
		return actionDocument, errorValue
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentModelCallCut, marshalEventBody(map[string]any{
		"model":           agentTurnRunner.modelInUse,
		"patienceSeconds": int(patience.Seconds()),
	}))
	return DecideAgentAction(ctx, agentTurnRunner.languageModel, state)
}

func (agentTurnRunner *AgentTurnRunner) saveStep(taskRunID string, taskStepID string, status agentcontract.TaskStatus, instruction string, output string) {
	agentTurnRunner.taskStepService.AddTaskStep(taskstate.TaskStep{
		TaskStepID:               taskStepID,
		TaskRunID:                taskRunID,
		AssignedAgentProfileName: "assistant",
		Instruction:              instruction,
		Status:                   status,
		Output:                   output,
	})
}

func (agentTurnRunner *AgentTurnRunner) appendEvent(taskRunID string, name string, body string) {
	agentTurnRunner.taskRunService.AppendTaskEvent(taskRunID, name, body)
}

func (agentTurnRunner *AgentTurnRunner) appendValidityReview(taskRunID string, phase string, validityState ValidityState) {
	if len(validityState.CheckedArtifacts) == 0 {
		return
	}
	body := map[string]any{
		"phase":            phase,
		"passed":           validityState.Passed,
		"checkedArtifacts": validityState.CheckedArtifacts,
		"invalidArtifacts": validityState.InvalidArtifacts,
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentValidityReview, marshalEventBody(body))
}

func (agentTurnRunner *AgentTurnRunner) toolInvocationContext(taskContext context.Context, effortContext context.Context, request AgentTurnRequest, toolName string) (context.Context, context.CancelFunc) {
	if !toolChangesSomething(request.ToolSet, toolName) {
		return context.WithCancel(effortContext)
	}
	return agentTurnRunner.changeFinishingContext(taskContext, request.EffortStartedAt)
}

func workClockRanOut(workContext context.Context, taskContext context.Context) bool {
	return taskContext.Err() == nil && errors.Is(workContext.Err(), context.DeadlineExceeded)
}

func toolChangesSomething(toolSet *toolcontract.ToolSet, toolName string) bool {
	if toolSet == nil {
		return false
	}
	toolDefinition, isKnown := toolSet.ToolDefinition(strings.TrimSpace(toolName))
	return isKnown && ToolDefinitionRequiresSideEffectEvidence(toolDefinition)
}

func marshalEventBody(value any) string {
	document, errorValue := json.Marshal(value)
	if errorValue != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(document)
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		trimmedValue := strings.TrimSpace(value)
		if trimmedValue != "" {
			return trimmedValue
		}
	}
	return ""
}

func (agentTurnRunner *AgentTurnRunner) requestTheCallAnswers(taskRunID string, request AgentTurnRequest, state *agentTaskState, toolName string, toolInput json.RawMessage) string {
	if observationID, isAwaitingIt := latestUnansweredRequestFor(agentTurnRunner.taskRunService.ListTaskEvent(taskRunID), toolName, toolInput); isAwaitingIt {
		return observationID
	}
	observationID := agentTurnRunner.nextUnusedObservationID(taskRunID, state.Observations)
	toolDefinition, _ := request.ToolSet.ToolDefinition(toolName)
	agentTurnRunner.recordToolRequest(taskRunID, agentcontract.ToolCallRequested{ObservationID: observationID, ToolName: toolName, Input: toolInput, SideEffectClass: toolcontract.ToolDefinitionSideEffectClass(toolDefinition)})
	return observationID
}

func withoutObservation(observations []turnObservation, observationID string) []turnObservation {
	kept := make([]turnObservation, 0, len(observations))
	for _, observation := range observations {
		if observation.ObservationID != observationID {
			kept = append(kept, observation)
		}
	}
	return kept
}

func (agentTurnRunner *AgentTurnRunner) recordCarriedOutCalls(ctx context.Context, taskRunID string, request AgentTurnRequest, state *agentTaskState, successfulToolCalls map[string]turnObservation) {
	holds := agentTurnRunner.unspentHolds(taskRunID)
	for _, carriedOutCall := range request.CarriedOutCalls {
		toolName := strings.TrimSpace(carriedOutCall.ToolName)
		if toolName == "" {
			continue
		}
		didDriftFromItsHold := agentTurnRunner.noteDriftFromHold(taskRunID, holds, carriedOutCall)
		observationID := agentTurnRunner.requestTheCallAnswers(taskRunID, request, state, toolName, carriedOutCall.ToolInput)
		state.Observations = withoutObservation(state.Observations, observationID)
		observation := agentTurnRunner.saveToolObservation(
			ctx, taskRunID, observationID, "", "", "", toolName, "", carriedOutCall.ToolInput, toolName,
			canonicalToolInput(carriedOutCall.ToolInput), carriedOutCall.Result,
			false, request.WorkspaceRootPath, time.Time{}, 0,
		)
		if didDriftFromItsHold {
			observation = observationNotingApprovalDrift(observation)
		}
		agentTurnRunner.recordToolObservation(ctx, taskRunID, state, turnActionDocument{
			Action:    "continue",
			ToolName:  toolName,
			ToolInput: carriedOutCall.ToolInput,
		}, successfulToolCalls, observation, "")
	}
}
