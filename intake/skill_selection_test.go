package intake

import (
	"context"
	"fmt"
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
	if strings.Join(fields.InitialSkillNames, ",") != "weather" {
		t.Fatalf("expected the decision model's judgement of the skills, got %v", fields.InitialSkillNames)
	}
	for _, request := range decisionModel.Requests() {
		_, asksAboutSkills := request.Questions[skillQuestionName(decisionMessageKey(0), "mail")]
		_, asksAboutTools := request.Questions[toolQuestionName(decisionMessageKey(0), "web_search")]
		if asksAboutSkills && asksAboutTools {
			t.Fatal("the skills are asked in a request of their own, so the tool batches keep their size")
		}
	}
}

func TestAQuestionIsJudgedForSkillsLikeWork(t *testing.T) {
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

	if strings.Join(decisions.Messages[0].TurnFields.InitialSkillNames, ",") != "weather" {
		t.Fatalf("how the company does a thing is asked as often as it is ordered, and the skill holds the answer to both, got %v", decisions.Messages[0].TurnFields.InitialSkillNames)
	}
}

func TestSkillsThatOverflowOneRequestAreAllStillAsked(t *testing.T) {
	request := skillTurnRequest(agentcontract.WorkNormal)
	request.AvailableSkills = nil
	for index := range 9 {
		request.AvailableSkills = append(request.AvailableSkills, agentcontract.SkillInstruction{Name: fmt.Sprintf("skill-%d", index), Description: strings.Repeat("guides work ", 20)})
	}
	messageKeys := everyMessageKey(request)
	skills := decisionSkillsOf(request.AvailableSkills)
	wholeByteCount := decisionRequestByteCount(skillSelectionRequest(request, messageKeys, skills))

	requests := skillRequestsWithinBudget(request, messageKeys, skills, wholeByteCount*3/4)

	askedSkillCount := 0
	for _, skillRequest := range requests {
		askedSkillCount += len(skillRequest.Questions)
	}
	if len(requests) < 2 || askedSkillCount != len(skills) {
		t.Fatalf("a skill left unasked is a skill the turn can never read, got %d requests asking about %d of %d skills", len(requests), askedSkillCount, len(skills))
	}
}
