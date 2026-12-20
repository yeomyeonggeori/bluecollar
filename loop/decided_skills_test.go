package loop

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func decidedSkillTurn(t *testing.T, hasDecidedSkills bool) (kernelIntakeTestServices, *countingSkillRetriever, AgentTurnResult) {
	t.Helper()
	services, skillRetriever, toolSet := weatherSkillKernel(t)
	request := sessionTurnRequest("모레 서울 날씨 어때?", time.Date(2026, time.December, 20, 9, 0, 0, 0, time.UTC))
	request.ToolSet = toolSet
	request.SkipSkillSelection = false
	routing := immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get")
	routing.Decision.HasDecidedSkills = hasDecidedSkills
	if hasDecidedSkills {
		routing.Decision.InitialSkillNames = []string{"weather"}
	}
	result, errorValue := services.kernel.RunPlannedTurn(context.Background(), request, routing)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return services, skillRetriever, result
}

func TestATurnWhoseSkillsTheDecisionModelJudgedSearchesForNone(t *testing.T) {
	services, skillRetriever, result := decidedSkillTurn(t, true)

	if skillRetriever.searchCount != 0 || taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "llm.call", llmcalls.SkillSearchQueriesSchemaName) {
		t.Fatal("skills the decision model already judged are not searched for again")
	}
	if !taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), agentcontract.TaskEventAgentInstructionsLoaded, `"reason":"decision_model"`) {
		t.Fatal("expected the judged skill to be the turn's skill")
	}
}

func TestATurnWhoseSkillsNobodyJudgedStillSearchesForThem(t *testing.T) {
	_, skillRetriever, _ := decidedSkillTurn(t, false)

	if skillRetriever.searchCount != 1 {
		t.Fatalf("a turn the decision model did not judge skills for searches as before, got %d searches", skillRetriever.searchCount)
	}
}
