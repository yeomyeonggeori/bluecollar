package intake

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func skillTurnRequest(work agentcontract.Work) turnclassification.IntakeDecisionRequest {
	request := addressedDecisionRequest("모레 서울 날씨 어때?")
	request.ToolSet = newTestToolSet([]string{"web_search", "task_add"})
	request.DecidedWork = work
	request.AvailableSkills = []agentcontract.SkillInstruction{
		{Name: "weather", Description: "Look up current and date-specific weather."},
		{Name: "mail", Description: "Read, search and send email."},
	}
	return request
}

func TestTheSkillsAWorkTurnFollowsAreJudgedBesideItsTools(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.InitialToolNames = []string{"web_search"}
	outcome.TurnDecision.InitialSkillNames = []string{"weather"}
	decisionModel := intaketest.NewDecisionModel(outcome)

	decisions, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), skillTurnRequest(agentcontract.WorkNormal), nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	fields := decisions.Messages[0].TurnFields
	if !fields.HasDecidedSkills || strings.Join(fields.InitialSkillNames, ",") != "weather" {
		t.Fatalf("expected the decision model's judgement of the skills, got %v decided=%v", fields.InitialSkillNames, fields.HasDecidedSkills)
	}
	for _, request := range decisionModel.Requests() {
		_, asksAboutSkills := request.Questions[skillQuestionName(decisionMessageKey(0), "mail")]
		_, asksAboutTools := request.Questions[toolQuestionName(decisionMessageKey(0), "web_search")]
		if asksAboutSkills && asksAboutTools {
			t.Fatal("the skills are asked in a request of their own, so the tool batches keep their size")
		}
	}
}

func TestATurnThatStartsNoWorkDecidesNoSkills(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.Route = agentcontract.TurnRouteAnswerQuestion
	outcome.TurnDecision.Classification = agentcontract.IntakeClassificationQuickReply
	outcome.TurnDecision.TaskShape = agentcontract.TaskShapeImmediateReply
	outcome.TurnDecision.InitialSkillNames = []string{"weather"}
	decisionModel := intaketest.NewDecisionModel(outcome)

	decisions, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), skillTurnRequest(""), nil)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if decisions.Messages[0].TurnFields.HasDecidedSkills {
		t.Fatal("a reply that starts no work follows no skill")
	}
}
