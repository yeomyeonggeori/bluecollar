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

	mutex    sync.Mutex
	scripted map[string]scriptedTurn
}

type scriptedTurn struct {
	outcome      Outcome
	isIntakeDone bool
}

var ErrLanguageModelUnavailable = errors.New("decision language model unavailable")

const turnDecisionInstruction = "Decide the turn for the newest message in the state that follows. Answer with exactly one JSON object for the schema."

func (decisionModel *LanguageModelDecisionModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if decisionModel.LanguageModel == nil {
		return model.DecisionResponse{}, ErrLanguageModelUnavailable
	}
	outcome, errorValue := decisionModel.outcomeFor(ctx, request)
	if errorValue != nil {
		return model.DecisionResponse{}, errorValue
	}
	return model.DecisionResponse{
		Answers:   Answers(request.Questions, func(string) Outcome { return outcome }),
		ModelName: decisionModel.ModelName,
	}, nil
}

func (decisionModel *LanguageModelDecisionModel) outcomeFor(ctx context.Context, request model.DecisionRequest) (Outcome, error) {
	decisionModel.mutex.Lock()
	defer decisionModel.mutex.Unlock()
	turnKey, errorValue := turnKeyOf(request.State)
	if errorValue != nil {
		return Outcome{}, errorValue
	}
	isIntake := !AsksOnlyAboutTools(request.Questions)
	turn, isScripted := decisionModel.scripted[turnKey]
	if !isScripted || (isIntake && turn.isIntakeDone) {
		outcome, errorValue := decisionModel.askTurn(ctx, request.State)
		if errorValue != nil {
			return Outcome{}, errorValue
		}
		turn = scriptedTurn{outcome: outcome}
	}
	turn.isIntakeDone = turn.isIntakeDone || isIntake
	if decisionModel.scripted == nil {
		decisionModel.scripted = map[string]scriptedTurn{}
	}
	decisionModel.scripted[turnKey] = turn
	return turn.outcome, nil
}

func turnKeyOf(state any) (string, error) {
	document, errorValue := json.Marshal(state)
	if errorValue != nil {
		return "", errorValue
	}
	var asked struct {
		Messages json.RawMessage `json:"messages"`
	}
	errorValue = json.Unmarshal(document, &asked)
	return string(asked.Messages), errorValue
}

func (decisionModel *LanguageModelDecisionModel) askTurn(ctx context.Context, state any) (Outcome, error) {
	structuredRequest, errorValue := turnDecisionRequest(state)
	if errorValue != nil {
		return Outcome{}, errorValue
	}
	response, errorValue := decisionModel.LanguageModel.GenerateStructuredResponse(ctx, structuredRequest)
	if errorValue != nil {
		return Outcome{}, errorValue
	}
	var turnDecision turnclassification.TurnDecision
	errorValue = json.Unmarshal([]byte(strings.TrimSpace(response.Content)), &turnDecision)
	return Outcome{TurnDecision: turnDecision}, errorValue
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
			"initialSkillNames":      stringListSchema(),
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
