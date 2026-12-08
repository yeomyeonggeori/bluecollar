package loop

import (
	"context"
	"fmt"
	"time"

	"github.com/yeomyeonggeori/bluecollar/turnclock"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

const maximumElapsedClosingDuration = time.Minute

// Every clock a level profile draws goes through here.
func (agentTurnRunner *AgentTurnRunner) setElapsedBudgetFromProfile(taskLevelProfile TaskLevelProfile) {
	agentTurnRunner.options.MaxElapsedSecond = agentTurnRunner.elapsedSecondForProfile(taskLevelProfile)
}

func (agentTurnRunner *AgentTurnRunner) elapsedSecondForProfile(taskLevelProfile TaskLevelProfile) int {
	budgetSecond := int(elapsedBudgetForProfile(taskLevelProfile, agentTurnRunner.iterationCostObserver.CostOfModelInUse()).Seconds())
	return agentTurnRunner.withinDeadline(budgetSecond)
}

func (agentTurnRunner *AgentTurnRunner) withinDeadline(budgetSecond int) int {
	if deadlineSecond := agentTurnRunner.options.DeadlineSecond; deadlineSecond > 0 {
		return min(budgetSecond, deadlineSecond)
	}
	return budgetSecond
}

func (agentTurnRunner *AgentTurnRunner) elapsedSecondForGrant(grantedProfile TaskLevelProfile) int {
	profileSecond := agentTurnRunner.elapsedSecondForProfile(grantedProfile)
	if agentTurnRunner.options.MaxElapsedSecond <= 0 || agentTurnRunner.options.MaxIterationCount <= 0 {
		return profileSecond
	}
	proportionalSecond := agentTurnRunner.options.MaxElapsedSecond * grantedProfile.MaxIterationCount / agentTurnRunner.options.MaxIterationCount
	return max(profileSecond, agentTurnRunner.withinDeadline(proportionalSecond))
}

func (agentTurnRunner *AgentTurnRunner) refreshElapsedBudget(taskLevel TaskLevel) {
	if agentTurnRunner.iterationCostObserver.CostOfModelInUse().CostPerIteration <= 0 {
		return
	}
	budgetBeforeRefresh := agentTurnRunner.options.MaxElapsedSecond
	agentTurnRunner.setElapsedBudgetFromProfile(TaskLevelProfileForLevel(taskLevel))
	if budgetBeforeRefresh > 0 && agentTurnRunner.options.MaxElapsedSecond < budgetBeforeRefresh {
		agentTurnRunner.options.MaxElapsedSecond = budgetBeforeRefresh
	}
}

func budgetCameFromTheLevel(options TurnOptions, taskLevel TaskLevel) bool {
	levelProfile := TaskLevelProfileForLevel(taskLevel)
	return options.MaxToolCallCount == levelProfile.MaxToolCallCount && options.MaxIterationCount == levelProfile.MaxIterationCount
}

func grantedBudgetObservation(observations []turnObservation, options TurnOptions) turnObservation {
	return newContentObservation(
		nextObservationIDForObservations(observations),
		"policy",
		"",
		fmt.Sprintf("Budget update: this task was resized and now has %d tool calls and %d steps in total. Any earlier budget check quoted the smaller budget and no longer applies.", options.MaxToolCallCount, options.MaxIterationCount),
	)
}

type budgetWall string

const (
	stepWall     budgetWall = "steps"
	toolCallWall budgetWall = "tool_calls"
	clockWall    budgetWall = "clock"
)

type levelGrant struct {
	Level             TaskLevel
	MaxIterationCount int
	MaxToolCallCount  int
	MaxElapsedSecond  int
}

func (agentTurnRunner *AgentTurnRunner) unspentGrant(state agentTaskState) (levelGrant, bool) {
	if state.didExtendBudgetOneLevel() || !budgetCameFromTheLevel(agentTurnRunner.options, state.Request.TaskLevel) {
		return levelGrant{}, false
	}
	grantedLevel, hasNextLevel := nextTaskLevel(state.Request.TaskLevel)
	if !hasNextLevel {
		return levelGrant{}, false
	}
	grantedProfile := TaskLevelProfileForLevel(grantedLevel)
	return levelGrant{
		Level:             grantedLevel,
		MaxIterationCount: grantedProfile.MaxIterationCount,
		MaxToolCallCount:  grantedProfile.MaxToolCallCount,
		MaxElapsedSecond:  agentTurnRunner.elapsedSecondForGrant(grantedProfile),
	}, true
}

func (grant levelGrant) raises(wall budgetWall, options TurnOptions) bool {
	switch wall {
	case clockWall:
		return options.ElapsedBudgetSource != ElapsedBudgetFromCaller && grant.MaxElapsedSecond > options.MaxElapsedSecond
	case toolCallWall:
		return grant.MaxToolCallCount > options.MaxToolCallCount
	default:
		return grant.MaxIterationCount > options.MaxIterationCount
	}
}

func (agentTurnRunner *AgentTurnRunner) extendBudgetOneLevelOnce(taskRunID string, state *agentTaskState, wall budgetWall) bool {
	grant, isUnspent := agentTurnRunner.unspentGrant(*state)
	if !isUnspent || !grant.raises(wall, agentTurnRunner.options) {
		return false
	}
	state.GrantedTaskLevel = grant.Level
	agentTurnRunner.options.MaxElapsedSecond = max(agentTurnRunner.options.MaxElapsedSecond, grant.MaxElapsedSecond)
	agentTurnRunner.options.MaxToolCallCount = grant.MaxToolCallCount
	agentTurnRunner.options.MaxIterationCount = grant.MaxIterationCount
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentBudgetExtendedOneLevel, marshalEventBody(map[string]any{
		"grantedLevel":      string(grant.Level),
		"wall":              string(wall),
		"maxToolCallCount":  grant.MaxToolCallCount,
		"maxIterationCount": grant.MaxIterationCount,
		"maxElapsedSecond":  agentTurnRunner.options.MaxElapsedSecond,
	}))
	return true
}

func (agentTurnRunner *AgentTurnRunner) currentEffortElapsed(ctx context.Context, turnStartedAt time.Time) bool {
	if turnStartedAt.IsZero() || agentTurnRunner.options.MaxElapsedSecond <= 0 {
		return false
	}
	return turnclock.ActiveSince(ctx, turnStartedAt) >= agentTurnRunner.maximumWorkDuration()
}

func (agentTurnRunner *AgentTurnRunner) currentEffortContext(parentContext context.Context, effortStartedAt time.Time) (context.Context, context.CancelFunc) {
	if effortStartedAt.IsZero() || agentTurnRunner.options.MaxElapsedSecond <= 0 {
		return context.WithCancel(parentContext)
	}
	return turnclock.WithActiveBudget(parentContext, effortStartedAt, agentTurnRunner.maximumWorkDuration())
}

func (agentTurnRunner *AgentTurnRunner) maximumWorkDuration() time.Duration {
	maximumElapsedDuration := time.Duration(agentTurnRunner.options.MaxElapsedSecond) * time.Second
	return workDurationWithinTotal(maximumElapsedDuration)
}

func workDurationWithinTotal(maximumElapsedDuration time.Duration) time.Duration {
	if maximumElapsedDuration <= 0 {
		return 0
	}
	return maximumElapsedDuration - elapsedClosingDuration(maximumElapsedDuration)
}

func elapsedClosingDuration(maximumElapsedDuration time.Duration) time.Duration {
	if maximumElapsedDuration <= 0 {
		return 0
	}
	closingDuration := maximumElapsedDuration / 3
	if closingDuration > maximumElapsedClosingDuration {
		return maximumElapsedClosingDuration
	}
	return closingDuration
}

func (agentTurnRunner *AgentTurnRunner) elapsedClosingContext(parentContext context.Context, effortStartedAt time.Time) (context.Context, context.CancelFunc) {
	if effortStartedAt.IsZero() || agentTurnRunner.options.MaxElapsedSecond <= 0 {
		return context.WithCancel(parentContext)
	}
	maximumElapsedDuration := time.Duration(agentTurnRunner.options.MaxElapsedSecond) * time.Second
	return turnclock.WithActiveBudget(parentContext, effortStartedAt, maximumElapsedDuration)
}

func (agentTurnRunner *AgentTurnRunner) changeFinishingContext(parentContext context.Context, effortStartedAt time.Time) (context.Context, context.CancelFunc) {
	if effortStartedAt.IsZero() || agentTurnRunner.options.MaxElapsedSecond <= 0 {
		return context.WithCancel(parentContext)
	}
	maximumElapsedDuration := time.Duration(agentTurnRunner.options.MaxElapsedSecond) * time.Second
	return turnclock.WithActiveBudget(parentContext, effortStartedAt, maximumElapsedDuration-closingReplyReserve(maximumElapsedDuration))
}

func closingReplyReserve(maximumElapsedDuration time.Duration) time.Duration {
	return elapsedClosingDuration(maximumElapsedDuration) / 2
}

func (agentTurnRunner *AgentTurnRunner) turnElapsed(ctx context.Context, turnStartedAt time.Time) time.Duration {
	if turnStartedAt.IsZero() {
		return 0
	}
	return turnclock.ActiveSince(ctx, turnStartedAt)
}
