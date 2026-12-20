package intake

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type intakeWaitingOnToolsModel struct {
	*intaketest.DecisionModel
	toolsAsked chan struct{}
	once       sync.Once
}

func (decisionModel *intakeWaitingOnToolsModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if _, asksAboutTools := request.Questions[singleToolChoiceQuestionName(decisionMessageKey(0))]; asksAboutTools {
		decisionModel.once.Do(func() { close(decisionModel.toolsAsked) })
		return decisionModel.DecisionModel.Decide(ctx, request)
	}
	select {
	case <-decisionModel.toolsAsked:
		return decisionModel.DecisionModel.Decide(ctx, request)
	case <-time.After(3 * time.Second):
		return model.DecisionResponse{}, errors.New("the intake was decided before the tool selection was asked")
	}
}

func TestATurnTheGatewayFoundWorkInAsksForItsToolsBesideTheIntake(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.ExpectedToolCount = agentcontract.ExpectedToolCountOne
	decisionModel := &intakeWaitingOnToolsModel{DecisionModel: intaketest.NewDecisionModel(outcome), toolsAsked: make(chan struct{})}
	request := addressedDecisionRequest("업무 추가해줘")
	request.ToolSet = newTestToolSet([]string{"task_add", "task_list"})
	request.DecidedWork = agentcontract.WorkNormal

	decisions, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), request, nil)
	if errorValue != nil {
		t.Fatalf("the tool selection reads nothing the intake decides, so asking it after the intake only adds its wait: %v", errorValue)
	}

	if !containsString(decisions.Messages[0].TurnFields.InitialToolNames, "task_add") {
		t.Fatalf("expected the one tool the turn needs, got %v", decisions.Messages[0].TurnFields.InitialToolNames)
	}
	if requests := decisionModel.Requests(); len(requests) != 2 {
		t.Fatalf("expected the intake and one tool request answering both shapes, got %d requests", len(requests))
	}
}

func TestATurnNobodyFoundWorkInAsksForToolsOnlyOnceTheIntakeSaysItStartsWork(t *testing.T) {
	decisionModel := intaketest.NewDecisionModel(startTaskOutcome())
	request := addressedDecisionRequest("업무 추가해줘")
	request.ToolSet = newTestToolSet([]string{"task_add", "task_list"})

	if _, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), request, nil); errorValue != nil {
		t.Fatal(errorValue)
	}

	requests := decisionModel.Requests()
	if len(requests) < 2 {
		t.Fatalf("expected the intake and then the tool selection, got %d requests", len(requests))
	}
	if _, asksAboutTools := requests[0].Questions[singleToolChoiceQuestionName(decisionMessageKey(0))]; asksAboutTools {
		t.Fatal("without the gateway's word that there is work, the intake goes first")
	}
}
