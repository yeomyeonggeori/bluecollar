package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const maxContractSkillArbitrationCandidates = 8

type contractSkillArbitrationStatus string

const (
	contractSkillArbitrationNotApplicable contractSkillArbitrationStatus = "not_applicable"
	contractSkillArbitrationSucceeded     contractSkillArbitrationStatus = "succeeded"
	contractSkillArbitrationFailed        contractSkillArbitrationStatus = "failed"
)

type contractSkillArbitrationResult struct {
	Arbitration contractSkillArbitration
	Status      contractSkillArbitrationStatus
}

type contractSkillArbitration struct {
	SelectedSkillNames []string `json:"selectedSkillNames"`
	RejectedSkillNames []string `json:"rejectedSkillNames"`
	UnmetPreconditions []string `json:"unmetPreconditions"`
	Reason             string   `json:"reason"`
}

type contractSkillCandidateCard struct {
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	ToolReferences  []string `json:"toolReferences,omitempty"`
	Score           float64  `json:"score,omitempty"`
	RetrievalReason string   `json:"retrievalReason,omitempty"`
	SourcePath      string   `json:"sourcePath,omitempty"`
	PromptExcerpt   string   `json:"promptExcerpt,omitempty"`
}

type contractSkillArbitrationVocabulary struct {
	SkillNames []string
}

func (skillSearchQueryRouter SkillSearchQueryRouter) ArbitrateContractSkills(ctx context.Context, request AgentRequest, candidates []SkillInstruction, candidateByName map[string]SkillCandidate) contractSkillArbitrationResult {
	if !requestHasOutcomeContractForSkillArbitration(request) || len(candidates) == 0 {
		return contractSkillArbitrationResult{Status: contractSkillArbitrationNotApplicable}
	}
	if skillSearchQueryRouter.languageModel == nil {
		return contractSkillArbitrationResult{Status: contractSkillArbitrationFailed}
	}
	candidates = limitSkillInstructions(candidates, maxContractSkillArbitrationCandidates)
	messages := contractSkillArbitrationMessages(request, candidates, candidateByName)
	vocabulary := buildContractSkillArbitrationVocabulary(candidates)
	schema := contractSkillArbitrationSchema(vocabulary)
	for attempt := 0; attempt < 2; attempt++ {
		arbitration, errorValue := skillSearchQueryRouter.generateContractSkillArbitration(ctx, messages, schema)
		if errorValue == nil {
			errorValue = validateContractSkillArbitration(arbitration, vocabulary)
		}
		if errorValue == nil {
			return contractSkillArbitrationResult{Arbitration: arbitration, Status: contractSkillArbitrationSucceeded}
		}
		messages = append(messages, model.Message{
			Role:    "system",
			Content: "The previous candidate was invalid. Return only exact enum values from the schema. Validation: " + errorValue.Error(),
		})
	}
	return contractSkillArbitrationResult{Status: contractSkillArbitrationFailed}
}

func (skillSearchQueryRouter SkillSearchQueryRouter) generateContractSkillArbitration(ctx context.Context, messages []model.Message, schema string) (contractSkillArbitration, error) {
	response, errorValue := skillSearchQueryRouter.languageModel.GenerateStructuredResponse(ctx, model.StructuredResponseRequest{
		Messages: messages,
		StructuredOutputSchema: model.StructuredOutputSchema{
			Name:               llmcalls.ContractSkillArbitrationSchemaName,
			Document:           schema,
			IsStrictlyEnforced: true,
		},
	})
	if errorValue != nil {
		return contractSkillArbitration{}, errorValue
	}
	var arbitration contractSkillArbitration
	errorValue = json.Unmarshal([]byte(response.Content), &arbitration)
	return arbitration, errorValue
}

func contractSkillArbitrationSchema(vocabulary contractSkillArbitrationVocabulary) string {
	document := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"selectedSkillNames", "rejectedSkillNames", "unmetPreconditions", "reason"},
		"properties": map[string]any{
			"selectedSkillNames": exactStringArraySchema(vocabulary.SkillNames, 3),
			"rejectedSkillNames": exactStringArraySchema(vocabulary.SkillNames, len(vocabulary.SkillNames)),
			"unmetPreconditions": map[string]any{
				"type":     "array",
				"maxItems": 8,
				"items":    map[string]any{"type": "string"},
			},
			"reason": map[string]any{"type": "string"},
		},
	}
	encodedDocument, _ := json.Marshal(document)
	return string(encodedDocument)
}

func exactStringArraySchema(values []string, maximumItems int) map[string]any {
	itemSchema := map[string]any{"type": "string"}
	if len(values) > 0 {
		itemSchema["enum"] = values
	} else {
		maximumItems = 0
	}
	return map[string]any{
		"type":     "array",
		"maxItems": maximumItems,
		"items":    itemSchema,
	}
}

func buildContractSkillArbitrationVocabulary(candidates []SkillInstruction) contractSkillArbitrationVocabulary {
	vocabulary := contractSkillArbitrationVocabulary{}
	for _, candidate := range candidates {
		vocabulary.SkillNames = appendUniqueStrings(vocabulary.SkillNames, candidate.Name)
	}
	return vocabulary
}

func validateContractSkillArbitration(arbitration contractSkillArbitration, vocabulary contractSkillArbitrationVocabulary) error {
	if len(arbitration.SelectedSkillNames)+len(arbitration.RejectedSkillNames) == 0 {
		return fmt.Errorf("no skill was selected or rejected")
	}
	if errorValue := validateExactContractNames(arbitration.SelectedSkillNames, stringSet(vocabulary.SkillNames)); errorValue != nil {
		return errorValue
	}
	return validateExactContractNames(arbitration.RejectedSkillNames, stringSet(vocabulary.SkillNames))
}

func validateExactContractNames(values []string, allowedValues map[string]bool) error {
	seenValues := map[string]bool{}
	for _, value := range values {
		if !allowedValues[value] || seenValues[value] {
			return fmt.Errorf("invalid value %s", value)
		}
		seenValues[value] = true
	}
	return nil
}

func requestHasOutcomeContractForSkillArbitration(request AgentRequest) bool {
	contract := request.ActiveGoal.OutcomeContract
	if len(artifactContractRequirementsForRequest(request)) > 0 {
		return true
	}
	for _, expectedResult := range normalizeExpectedResults(contract.ExpectedResults) {
		if expectedResult.Required && strings.TrimSpace(expectedResult.Type) != "" {
			return true
		}
	}
	return false
}

func contractSkillArbitrationMessages(request AgentRequest, candidates []SkillInstruction, candidateByName map[string]SkillCandidate) []model.Message {
	messages := []model.Message{{
		Role: "system",
		Content: strings.Join([]string{
			"You decide which already retrieved SKILL.md candidates should be loaded for the current outcome contract.",
			"Select only skill names from the candidate list. Do not invent skills or tools.",
			"The latest user request is authoritative. Use prior conversation only to understand the current requested outcome.",
			"Choose capabilities needed to create, verify, deliver, or update the required result. Do not select skills merely because the requested content mentions their domain.",
			"If no candidate is useful for the contract, return an empty selectedSkillNames array and reject the unsuitable candidates.",
		}, " "),
	}, {
		Role:    "system",
		Content: "Available tools: " + strings.Join(skillSearchAvailableToolNames(request), ", "),
	}, {
		Role:    "system",
		Content: "Outcome contract: " + outcomeContractJSON(request.ActiveGoal.OutcomeContract),
	}}
	if goalDescription := activeGoalDescriptionForPrompt(request.ActiveGoal, request.Prompt); goalDescription != "" {
		messages = append(messages, model.Message{Role: "system", Content: goalDescription})
	}
	if contextDescription := buildVisibleContextDescription(request.VisibleContext, request.Company.TimeZone); contextDescription != "" {
		messages = append(messages, model.Message{Role: "system", Content: contextDescription})
	}
	if scheduledRunDescription := scheduledRunDescriptionForPrompt(request.ScheduledRun); scheduledRunDescription != "" {
		messages = append(messages, model.Message{Role: "system", Content: scheduledRunDescription})
	}
	messages = append(messages, model.Message{
		Role:    "system",
		Content: "Candidate skills: " + contractSkillCandidateCardsJSON(candidates, candidateByName),
	})
	messages = append(messages, model.Message{Role: "user", Content: request.Prompt})
	return messages
}

func contractSkillCandidateCardsJSON(candidates []SkillInstruction, candidateByName map[string]SkillCandidate) string {
	cards := []contractSkillCandidateCard{}
	for _, candidate := range candidates {
		skillCandidate := candidateByName[candidate.Name]
		cards = append(cards, contractSkillCandidateCard{
			Name:            candidate.Name,
			Description:     strings.TrimSpace(candidate.Description),
			ToolReferences:  appendUniqueStrings(candidate.ToolReferences),
			Score:           skillCandidate.Score,
			RetrievalReason: skillCandidate.Reason,
			SourcePath:      strings.TrimSpace(candidate.Source.Path),
			PromptExcerpt:   trimTextForSkillArbitration(candidate.Prompt, 1800),
		})
	}
	document, errorValue := json.Marshal(cards)
	if errorValue != nil {
		return "[]"
	}
	return string(document)
}

func limitSkillInstructions(skillInstructions []SkillInstruction, limit int) []SkillInstruction {
	if limit <= 0 || len(skillInstructions) <= limit {
		return skillInstructions
	}
	return skillInstructions[:limit]
}

func trimTextForSkillArbitration(value string, limit int) string {
	value = strings.TrimSpace(value)
	if limit <= 0 || len([]rune(value)) <= limit {
		return value
	}
	runes := []rune(value)
	return strings.TrimSpace(string(runes[:limit]))
}
