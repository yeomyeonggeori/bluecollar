package loop

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

func TestTheCallThatWritesTheSkillSearchIsRecordedWithTheTurn(t *testing.T) {
	services, _, toolSet := weatherSkillKernel(t)
	services.kernel.UseLanguageModelProvider(&sequenceLanguageModel{contents: []string{finishMessageDocument("네.")}})
	queryModel := &sequenceLanguageModel{contents: []string{`{"queries":[{"description":"Look up tomorrow's weather in Seoul."}]}`}}
	services.kernel.UseIntakeLanguageModelProvider(agentcontract.ObserveLanguageModel(queryModel, func(agentcontract.LLMCallRecord) {}))
	request := sessionTurnRequest("내일 서울 날씨 어때?", time.Date(2026, time.December, 20, 9, 0, 0, 0, time.UTC))
	request.ToolSet = toolSet
	request.SkipSkillSelection = false

	result, errorValue := services.kernel.RunPlannedTurn(context.Background(), request, immediateReplyRouting(agentcontract.ExpectedToolCountOne, "weather_get"))
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	if !taskEventsContain(services.taskEventService.ListTaskEvent(result.TaskRun.TaskRunID), "llm.call", llmcalls.SkillSearchQueriesSchemaName) {
		t.Fatal("a model call the turn waits on before its first step, recorded nowhere, can be neither measured nor paid for")
	}
}
