package intake

import (
	"strings"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const likelySkillCountLimit = 3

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
	state := buildDecisionState(request, nil)
	state.AvailableSkills = skills
	state.SkillGuidance = skillLikelihoodGuidance
	skillRequest := model.DecisionRequest{State: state, Questions: newQuestionBuilder(request).skillQuestions(messageKeys, skillNamesOf(skills))}
	if decisionRequestByteCount(skillRequest) > decisionRequestByteBudget {
		return nil
	}
	return []model.DecisionRequest{skillRequest}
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

func withLikelySkills(request turnclassification.IntakeDecisionRequest, decisions turnclassification.IntakeDecisions, messageKeys []string, answers map[string]model.DecisionAnswer) turnclassification.IntakeDecisions {
	skillNames := skillNamesOf(decisionSkillsOf(request.AvailableSkills))
	if len(skillNames) == 0 {
		return decisions
	}
	for index := range decisions.Messages {
		messageKey := decisionMessageKey(index)
		if !containsText(messageKeys, messageKey) {
			continue
		}
		probabilityBySkillName, errorValue := answerReader{answers: answers, messageKey: messageKey}.probabilities(agentcontract.IntakeQuestionPrefixSkill, skillNames)
		if errorValue != nil {
			continue
		}
		decisions.Messages[index].TurnFields.InitialSkillNames = selectLikelyToolNames(probabilityBySkillName, skillNames, likelySkillCountLimit)
		decisions.Messages[index].TurnFields.HasDecidedSkills = true
	}
	return decisions
}

func containsText(texts []string, wanted string) bool {
	for _, text := range texts {
		if text == wanted {
			return true
		}
	}
	return false
}
