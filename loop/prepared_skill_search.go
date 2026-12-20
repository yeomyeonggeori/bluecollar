package loop

import (
	"context"
	"slices"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type preparedSkillSearch struct {
	messages   []model.Message
	done       chan struct{}
	querySet   SkillSearchQuerySet
	isBuilt    bool
	records    []agentcontract.LLMCallRecord
	isConsumed bool
}

type preparedSkillSearchKey struct{}

func (agentKernel *AgentKernel) BeginSkillSearchBesideTheRouting(ctx context.Context, turnRequest AgentTurnRequest) context.Context {
	if !turnRequestCarriesWork(turnRequest) {
		return ctx
	}
	request := agentRequestFromTurnRequest(turnRequest)
	router := NewSkillSearchQueryRouter(agentKernel.classificationLanguageModel())
	prepared := &preparedSkillSearch{messages: router.buildMessages(request), done: make(chan struct{})}
	ledger := &intakeCallLedger{SchemaNames: llmcalls.SkillSelectionSchemaNames}
	go func() {
		defer close(prepared.done)
		prepared.querySet, prepared.isBuilt = router.Build(agentcontract.WithLLMCallObserver(ctx, ledger.Observe), request)
		prepared.records = ledger.Records
	}()
	return context.WithValue(ctx, preparedSkillSearchKey{}, prepared)
}

func turnRequestCarriesWork(turnRequest AgentTurnRequest) bool {
	switch turnRequest.DecidedWork {
	case agentcontract.WorkEasy, agentcontract.WorkNormal, agentcontract.WorkHard:
		return true
	default:
		return false
	}
}

func (skillSearchQueryRouter SkillSearchQueryRouter) queriesFor(ctx context.Context, request AgentRequest) (SkillSearchQuerySet, bool) {
	prepared, isPrepared := ctx.Value(preparedSkillSearchKey{}).(*preparedSkillSearch)
	if !isPrepared || !slices.EqualFunc(prepared.messages, skillSearchQueryRouter.buildMessages(request), isSameMessage) {
		return skillSearchQueryRouter.Build(ctx, request)
	}
	select {
	case <-prepared.done:
	case <-ctx.Done():
		return SkillSearchQuerySet{}, false
	}
	prepared.isConsumed = true
	return prepared.querySet, prepared.isBuilt
}

func isSameMessage(first model.Message, second model.Message) bool {
	return first.Role == second.Role && first.Content == second.Content
}

func consumedSkillSearchRecords(ctx context.Context) []agentcontract.LLMCallRecord {
	prepared, isPrepared := ctx.Value(preparedSkillSearchKey{}).(*preparedSkillSearch)
	if !isPrepared || !prepared.isConsumed {
		return nil
	}
	return prepared.records
}
