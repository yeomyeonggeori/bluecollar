package intaketest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

type LanguageModelDecisionModel struct {
	LanguageModel model.LanguageModelProvider
	ModelName     string

	mutex         sync.Mutex
	routedOutcome Outcome
	hasRoutedTurn bool
}

var ErrLanguageModelUnavailable = errors.New("decision language model unavailable")

const turnDecisionInstruction = "Decide the turn for the newest message in the state that follows. Answer with exactly one JSON object for the schema."

func (decisionModel *LanguageModelDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if decisionModel.LanguageModel == nil {
		return model.DecisionResponse{}, ErrLanguageModelUnavailable
	}
	if outcome, isRouted := decisionModel.routedTurn(); isRouted && AsksOnlyAboutTools(request.Questions) {
		return model.DecisionResponse{Answers: Answers(request.Questions, func(string) Outcome { return outcome }), ModelName: decisionModel.ModelName}, nil
	}
	structuredRequest, errorValue := turnDecisionRequest(request.State)
	if errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	response, errorValue := decisionModel.LanguageModel.GenerateStructuredResponse(ctx, structuredRequest)
	if errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	var turnDecision turnclassification.TurnDecision
	if errorValue := json.Unmarshal([]byte(strings.TrimSpace(response.Content)), &turnDecision); errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	outcome := Outcome{TurnDecision: turnDecision}
	decisionModel.rememberRoutedTurn(outcome)
	return model.DecisionResponse{
		Answers:   Answers(request.Questions, func(string) Outcome { return outcome }),
		ModelName: decisionModel.ModelName,
	}, nil
}

func (decisionModel *LanguageModelDecisionModel) routedTurn() (Outcome, bool) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	return decisionModel.routedOutcome, decisionModel.hasRoutedTurn
}

func (decisionModel *LanguageModelDecisionModel) rememberRoutedTurn(outcome Outcome) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	decisionModel.routedOutcome = outcome
	decisionModel.hasRoutedTurn = true
}

func AsksOnlyAboutTools(questions map[string]model.DecisionQuestion) bool {
	for questionName := range questions {
		if !isToolQuestionName(questionName) {
			return false
		}
	}
	return len(questions) > 0
}

func isToolQuestionName(questionName string) bool {
	return strings.Contains(questionName, "."+agentcontract.IntakeQuestionPrefixTool) || strings.Contains(questionName, "."+agentcontract.IntakeQuestionPrefixSkill) || strings.HasSuffix(questionName, "."+agentcontract.IntakeQuestionSingleToolChoice)
}

func turnDecisionRequest(state any) (model.StructuredResponseRequest, error) {
	stateDocument, errorValue := json.Marshal(state)
	if errorValue != nil {
		return model.StructuredResponseRequest{}, errorValue
	}
	schemaDocument, errorValue := turnDecisionSchema()
	if errorValue != nil {
		return model.StructuredResponseRequest{}, errorValue
	}
	return model.StructuredResponseRequest{
		Messages: []model.Message{
			{Role: "system", Content: turnDecisionInstruction},
			{Role: "user", Content: string(stateDocument)},
		},
		StructuredOutputSchema: model.StructuredOutputSchema{
			Name:               llmcalls.TurnRouterSchemaName,
			Document:           schemaDocument,
			IsStrictlyEnforced: true,
		},
	}, nil
}

func turnDecisionSchema() (string, error) {
	document, errorValue := json.Marshal(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"route":                  namedOptionSchema(agentcontract.TurnRouteNames),
			"classification":         namedOptionSchema(agentcontract.IntakeClassificationNames),
			"taskShape":              namedOptionSchema(agentcontract.TaskShapeNames),
			"level":                  namedOptionSchema(agentcontract.IntakeTaskLevelNames),
			"deliverableKind":        namedOptionSchema(agentcontract.DeliverableKindNames),
			"priorTaskReference":     namedOptionSchema(agentcontract.PriorTaskReferenceNames),
			"responseLanguage":       map[string]any{"type": "string"},
			"requestedOutputFormats": stringListSchema(),
			"initialToolNames":       stringListSchema(),
			"reason":                 map[string]any{"type": "string"},
			"userFacingReply":        map[string]any{"type": "string"},
		},
		"required":             []string{"route", "classification", "taskShape", "level", "responseLanguage"},
		"additionalProperties": false,
	})
	return string(document), errorValue
}

func namedOptionSchema(names []string) map[string]any {
	return map[string]any{"type": "string", "enum": names}
}

func stringListSchema() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
}
