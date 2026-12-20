package loop

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type signallingQueryModel struct {
	sequenceLanguageModel
	asked chan struct{}
}

func (languageModel *signallingQueryModel) GenerateStructuredResponse(ctx context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	response, errorValue := languageModel.sequenceLanguageModel.GenerateStructuredResponse(ctx, request)
	languageModel.asked <- struct{}{}
	return response, errorValue
}

func skillSearchTurn(t *testing.T, prompt string, work agentcontract.Work) (kernelIntakeTestServices, AgentTurnRequest, *signallingQueryModel) {
	t.Helper()
	services, _, toolSet := weatherSkillKernel(t)
	services.kernel.UseLanguageModelProvider(&sequenceLanguageModel{contents: []string{finishMessageDocument("네."), finishMessageDocument("네.")}})
	queryModel := &signallingQueryModel{sequenceLanguageModel: sequenceLanguageModel{contents: []string{`{"queries":[{"description":"Look up the weather."}]}`, `{"queries":[{"description":"Look up the weather."}]}`}}, asked: make(chan struct{}, 2)}
	services.kernel.UseIntakeLanguageModelProvider(agentcontract.ObserveLanguageModel(queryModel, func(agentcontract.LLMCallRecord) {}))
	request := sessionTurnRequest(prompt, time.Date(2026, time.December, 20, 9, 0, 0, 0, time.UTC))
	request.ToolSet = toolSet
	request.SkipSkillSelection = false
	request.DecidedWork = work
	return services, request, queryModel
}

func TestAWorkTurnsSkillSearchIsWrittenWhileTheTurnIsRoutedAndOnlyOnce(t *testing.T) {
	services, request, queryModel := skillSearchTurn(t, "내일 서울 날씨 어때?", agentcontract.WorkNormal)

	ctx := services.kernel.BeginSkillSearchBesideTheRouting(context.Background(), request)
	select {
	case <-queryModel.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the skill search waits on nothing the routing decides, so it starts before the turn is routed")
	}
	result, errorValue := services.kernel.RunPlannedTurn(ctx, request, immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get"))
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if len(queryModel.requests) != 1 {
		t.Fatalf("expected the search written once, got %d", len(queryModel.requests))
	}
	if !taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "llm.call", llmcalls.SkillSearchQueriesSchemaName) {
		t.Fatal("the search written beside the routing is still a call the turn made and is recorded with it")
	}
}

func TestATurnTheGatewayFoundNoWorkInWritesNoSkillSearchAhead(t *testing.T) {
	services, request, queryModel := skillSearchTurn(t, "고마워", agentcontract.WorkNone)

	services.kernel.BeginSkillSearchBesideTheRouting(context.Background(), request)
	time.Sleep(50 * time.Millisecond)

	if len(queryModel.requests) != 0 {
		t.Fatal("a reply that needs no skill would pay for a search nobody reads")
	}
}

func TestASkillSearchWrittenForOtherWordsIsWrittenAgain(t *testing.T) {
	services, request, queryModel := skillSearchTurn(t, "내일 서울 날씨 어때?", agentcontract.WorkNormal)
	ctx := services.kernel.BeginSkillSearchBesideTheRouting(context.Background(), request)
	<-queryModel.asked
	request.Prompt = "모레 부산 날씨 어때?"

	if _, errorValue := services.kernel.RunPlannedTurn(ctx, request, immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get")); errorValue != nil {
		t.Fatal(errorValue)
	}

	if len(queryModel.requests) != 2 {
		t.Fatalf("a search written for other words cannot stand for this request, got %d searches", len(queryModel.requests))
	}
}
