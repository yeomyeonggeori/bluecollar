package intake

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const skillLikelihoodGuidanceReference = "Judge it by skillLikelihoodGuidance in the state."

const skillLikelihoodGuidance = "Every question of the form \"Will the work follow <skill>?\" names one skill from availableSkills, whose description says what work its instructions guide. " +
	"Answer with how likely the work this message asks for is to need that skill's instructions at any point before the work is done. " +
	"Do not raise a skill because its name shares a word with the message or because it might conceivably help; raise it when the work plainly is what the skill describes. " +
	"Raise nothing when the message needs no skill at all."

type decisionSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func decisionSkillsOf(skills []agentcontract.SkillInstruction) []decisionSkill {
	described := make([]decisionSkill, 0, len(skills))
	for _, skill := range skills {
		name := strings.TrimSpace(skill.Name)
		if name == "" {
			continue
		}
		description := strings.Join(nonEmptyTexts(skill.Description, skill.WhenToUse), " ")
		described = append(described, decisionSkill{Name: name, Description: clipToolDescription(description)})
	}
	return described
}

func nonEmptyTexts(texts ...string) []string {
	kept := []string{}
	for _, text := range texts {
		if trimmedText := strings.TrimSpace(text); trimmedText != "" {
			kept = append(kept, trimmedText)
		}
	}
	return kept
}

func skillNamesOf(skills []decisionSkill) []string {
	names := make([]string, 0, len(skills))
	for _, skill := range skills {
		names = append(names, skill.Name)
	}
	return names
}

func skillSelectionRequests(request turnclassification.IntakeDecisionRequest, messageKeys []string) []model.DecisionRequest {
	skills := decisionSkillsOf(request.AvailableSkills)
	if len(skills) == 0 || len(messageKeys) == 0 {
		return nil
	}
	return skillRequestsWithinBudget(request, messageKeys, skills, decisionRequestByteBudget)
}

func skillRequestsWithinBudget(request turnclassification.IntakeDecisionRequest, messageKeys []string, skills []decisionSkill, byteBudget int) []model.DecisionRequest {
	skillRequest := skillSelectionRequest(request, messageKeys, skills)
	if len(skills) < 2 || decisionRequestByteCount(skillRequest) <= byteBudget {
		return []model.DecisionRequest{skillRequest}
	}
	middle := len(skills) / 2
	return append(
		skillRequestsWithinBudget(request, messageKeys, skills[:middle], byteBudget),
		skillRequestsWithinBudget(request, messageKeys, skills[middle:], byteBudget)...,
	)
}

func skillSelectionRequest(request turnclassification.IntakeDecisionRequest, messageKeys []string, skills []decisionSkill) model.DecisionRequest {
	state := buildDecisionState(request, nil)
	state.AvailableSkills = skills
	state.SkillGuidance = skillLikelihoodGuidance
	return model.DecisionRequest{State: state, Questions: newQuestionBuilder(request).skillQuestions(messageKeys, skillNamesOf(skills))}
}

func (builder questionBuilder) skillQuestions(messageKeys []string, skillNames []string) map[string]model.DecisionQuestion {
	questions := map[string]model.DecisionQuestion{}
	for _, messageKey := range messageKeys {
		for _, skillName := range skillNames {
			questions[skillQuestionName(messageKey, skillName)] = builder.likelySkillQuestion(messageKey, skillName)
		}
	}
	return questions
}

func (builder questionBuilder) likelySkillQuestion(messageKey string, skillName string) model.DecisionQuestion {
	return model.NoulQuestion{
		Instructions:     builder.about(messageKey) + "Will the work follow " + skillName + "? " + skillLikelihoodGuidanceReference,
		TrueDescription:  "the work plainly is what that skill describes",
		FalseDescription: "its name merely shares a word with the message, or it might conceivably help",
	}.Question()
}

func skillQuestionName(messageKey string, skillName string) string {
	return messageKey + "." + agentcontract.IntakeQuestionPrefixSkill + skillName
}

type skillSelectionAhead struct {
	calls []decisionCall
	done  chan struct{}
}

func (planner DecisionPlanner) beginSkillSelection(ctx context.Context, request turnclassification.IntakeDecisionRequest) *skillSelectionAhead {
	ahead := &skillSelectionAhead{done: make(chan struct{})}
	go func() {
		defer close(ahead.done)
		ahead.calls = planner.decideEveryRequest(ctx, skillSelectionRequests(request, everyMessageKey(request)))
	}()
	return ahead
}

func withLikelySkills(request turnclassification.IntakeDecisionRequest, decisions turnclassification.IntakeDecisions, callLedger *llmcalls.IntakeCallLedger, ahead *skillSelectionAhead) turnclassification.IntakeDecisions {
	<-ahead.done
	callError := firstCallError(ahead.calls)
	recordDecisionCalls(observerOf(callLedger), ahead.calls, decisionCallContext{errorValue: callError})
	if callError != nil {
		return decisions
	}
	skillNames := skillNamesOf(decisionSkillsOf(request.AvailableSkills))
	answers := mergedDecisionAnswers(ahead.calls)
	for index := range decisions.Messages {
		probabilityBySkillName, errorValue := answerReader{answers: answers, messageKey: decisionMessageKey(index)}.probabilities(agentcontract.IntakeQuestionPrefixSkill, skillNames)
		if errorValue != nil {
			continue
		}
		decisions.Messages[index].TurnFields.InitialSkillNames = selectLikelyToolNames(probabilityBySkillName, skillNames, len(skillNames))
	}
	return decisions
}
