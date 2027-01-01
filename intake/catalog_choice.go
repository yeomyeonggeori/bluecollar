package intake

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

const likelyEntryProbabilityThreshold = 0.3
const openShelfProbabilityThreshold = 0.1
const recordedProbabilityFloor = 0.05

type catalogQuestionnaire struct {
	request     turnclassification.IntakeDecisionRequest
	messageKeys []string
	subject     catalogSubject
}

type catalogChoice struct {
	subject        catalogSubject
	entries        []catalogEntry
	shelfCount     int
	openShelfCount int
	calls          []decisionCall
	answers        map[string]model.DecisionAnswer
	unexamined     []catalogEntry
}

func (planner DecisionPlanner) beginChoosing(ctx context.Context, request turnclassification.IntakeDecisionRequest, subject catalogSubject, entries []catalogEntry) <-chan catalogChoice {
	chosen := make(chan catalogChoice, 1)
	go func() { chosen <- planner.choose(ctx, request, subject, entries) }()
	return chosen
}

func (planner DecisionPlanner) choose(ctx context.Context, request turnclassification.IntakeDecisionRequest, subject catalogSubject, entries []catalogEntry) catalogChoice {
	questionnaire := catalogQuestionnaire{request: request, messageKeys: everyMessageKey(request), subject: subject}
	choice := catalogChoice{subject: subject, entries: entries}
	candidates, entryRequests := entries, questionnaire.entryRequests(entries)
	if len(entryRequests) > maxConcurrentDecisionRequestCount {
		shelves := shelvesOf(entries)
		choice.calls = planner.decideEveryRequest(ctx, questionnaire.shelfRequests(shelves))
		shelfAnswers := mergedDecisionAnswers(choice.calls)
		openShelves := questionnaire.openShelves(shelves, shelfAnswers)
		choice.shelfCount, choice.openShelfCount = len(shelves), len(openShelves)
		choice.unexamined = entriesOn(questionnaire.unansweredShelves(shelves, shelfAnswers))
		candidates = entriesOn(openShelves)
		entryRequests = questionnaire.entryRequests(candidates)
	}
	choice.calls = append(choice.calls, planner.decideEveryRequest(ctx, entryRequests)...)
	choice.answers = mergedDecisionAnswers(choice.calls)
	choice.unexamined = append(choice.unexamined, questionnaire.unansweredEntries(candidates, choice.answers)...)
	return choice
}

func (questionnaire catalogQuestionnaire) entryRequests(entries []catalogEntry) []model.DecisionRequest {
	return requestsFilledWith(entries, questionnaire.entryRequest)
}

func (questionnaire catalogQuestionnaire) entryRequest(entries []catalogEntry) model.DecisionRequest {
	state := buildDecisionState(questionnaire.request)
	state.Catalog, state.LikelihoodGuidance = entries, questionnaire.subject.entryGuidance
	questions := map[string]model.DecisionQuestion{}
	for _, messageKey := range questionnaire.messageKeys {
		for _, entry := range entries {
			questions[questionnaire.subject.entryQuestionName(messageKey, entry.Name)] = questionnaire.subject.entryQuestion(questionnaire.about(messageKey), entry.Name)
		}
	}
	return model.DecisionRequest{State: state, Questions: questions}
}

func (questionnaire catalogQuestionnaire) shelfRequests(shelves []catalogShelf) []model.DecisionRequest {
	return requestsFilledWith(shelves, questionnaire.shelfRequest)
}

func (questionnaire catalogQuestionnaire) shelfRequest(shelves []catalogShelf) model.DecisionRequest {
	state := buildDecisionState(questionnaire.request)
	state.Shelves, state.LikelihoodGuidance = shelves, questionnaire.subject.shelfGuidance
	questions := map[string]model.DecisionQuestion{}
	for _, messageKey := range questionnaire.messageKeys {
		for _, shelf := range shelves {
			questions[shelfQuestionName(messageKey, shelf.Name)] = questionnaire.subject.shelfQuestion(questionnaire.about(messageKey), shelf.Name)
		}
	}
	return model.DecisionRequest{State: state, Questions: questions}
}

func (questionnaire catalogQuestionnaire) about(messageKey string) string {
	return newQuestionBuilder(questionnaire.request).about(messageKey)
}

func (questionnaire catalogQuestionnaire) openShelves(shelves []catalogShelf, answers map[string]model.DecisionAnswer) []catalogShelf {
	openShelves := []catalogShelf{}
	for _, shelf := range shelves {
		for _, messageKey := range questionnaire.messageKeys {
			if answers[shelfQuestionName(messageKey, shelf.Name)].Noul >= openShelfProbabilityThreshold {
				openShelves = append(openShelves, shelf)
				break
			}
		}
	}
	return openShelves
}

func (questionnaire catalogQuestionnaire) unansweredShelves(shelves []catalogShelf, answers map[string]model.DecisionAnswer) []catalogShelf {
	return slices.DeleteFunc(slices.Clone(shelves), func(shelf catalogShelf) bool {
		return questionnaire.isAnswered(answers, func(messageKey string) string { return shelfQuestionName(messageKey, shelf.Name) })
	})
}

func (questionnaire catalogQuestionnaire) unansweredEntries(entries []catalogEntry, answers map[string]model.DecisionAnswer) []catalogEntry {
	return slices.DeleteFunc(slices.Clone(entries), func(entry catalogEntry) bool {
		return questionnaire.isAnswered(answers, func(messageKey string) string {
			return questionnaire.subject.entryQuestionName(messageKey, entry.Name)
		})
	})
}

func (questionnaire catalogQuestionnaire) isAnswered(answers map[string]model.DecisionAnswer, questionNameFor func(messageKey string) string) bool {
	for _, messageKey := range questionnaire.messageKeys {
		if _, hasAnswer := answers[questionNameFor(messageKey)]; !hasAnswer {
			return false
		}
	}
	return true
}

func entriesOn(shelves []catalogShelf) []catalogEntry {
	entries := []catalogEntry{}
	for _, shelf := range shelves {
		entries = append(entries, shelf.entries...)
	}
	return entries
}

func (subject catalogSubject) entryQuestionName(messageKey string, entryName string) string {
	return messageKey + "." + subject.questionPrefix + entryName
}

func shelfQuestionName(messageKey string, shelfName string) string {
	return messageKey + "." + agentcontract.IntakeQuestionPrefixShelf + shelfName
}

func requestsFilledWith[Item any](items []Item, requestOf func([]Item) model.DecisionRequest) []model.DecisionRequest {
	if len(items) == 0 {
		return nil
	}
	request := requestOf(items)
	byteCount := decisionRequestByteCount(request)
	if len(items) == 1 || byteCount <= decisionRequestByteBudget {
		return []model.DecisionRequest{request}
	}
	partCount := min((byteCount+decisionRequestByteBudget-1)/decisionRequestByteBudget, len(items))
	requests := []model.DecisionRequest{}
	for part := range partCount {
		requests = append(requests, requestsFilledWith(items[part*len(items)/partCount:(part+1)*len(items)/partCount], requestOf)...)
	}
	return requests
}

func (choice catalogChoice) probabilities(messageKey string) map[string]float64 {
	probabilityByName := map[string]float64{}
	for _, entry := range choice.entries {
		if answer, isAnswered := choice.answers[choice.subject.entryQuestionName(messageKey, entry.Name)]; isAnswered {
			probabilityByName[entry.Name] = answer.Noul
		}
	}
	return probabilityByName
}

func (choice catalogChoice) likelyNames(messageKey string) []string {
	return namesAtLeast(likelyEntryProbabilityThreshold, choice.probabilities(messageKey))
}

func (choice catalogChoice) likelyEntries(messageKey string) []catalogEntry {
	entryByName := map[string]catalogEntry{}
	for _, entry := range choice.entries {
		entryByName[entry.Name] = entry
	}
	likely := []catalogEntry{}
	for _, name := range choice.likelyNames(messageKey) {
		likely = append(likely, entryByName[name])
	}
	return likely
}

func namesAtLeast(threshold float64, probabilityByName map[string]float64) []string {
	var names []string
	for name, probability := range probabilityByName {
		if probability >= threshold {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(left int, right int) bool {
		if probabilityByName[names[left]] != probabilityByName[names[right]] {
			return probabilityByName[names[left]] > probabilityByName[names[right]]
		}
		return names[left] < names[right]
	})
	return names
}

func everyMessageKey(request turnclassification.IntakeDecisionRequest) []string {
	messageKeys := make([]string, 0, len(request.Messages))
	for index := range request.Messages {
		messageKeys = append(messageKeys, decisionMessageKey(index))
	}
	return messageKeys
}

func decisionRequestByteCount(request model.DecisionRequest) int {
	document, errorValue := json.Marshal(request)
	if errorValue != nil {
		return math.MaxInt
	}
	return len(document)
}

func (planner DecisionPlanner) Equip(ctx context.Context, need agentcontract.ToolSelectionNeed) (agentcontract.EquippedTools, error) {
	if planner.decisionModel == nil {
		return agentcontract.EquippedTools{}, ErrDecisionModelUnavailable
	}
	if strings.TrimSpace(need.Need) == "" {
		return agentcontract.EquippedTools{}, nil
	}
	request := turnclassification.IntakeDecisionRequest{
		Messages:          []turnclassification.IntakeDecisionMessage{{MessageID: "tool-need", Prompt: strings.TrimSpace(need.Need)}},
		ToolSet:           need.ToolSet,
		CallableToolNames: need.CallableToolNames,
	}
	toolsAhead := planner.beginChoosing(ctx, request, toolCatalog, toolEntriesOf(request))
	skills := planner.choose(ctx, request, skillCatalog, skillEntriesOf(need.AvailableSkills))
	tools := <-toolsAhead
	messageKey := decisionMessageKey(0)
	tools.record(need.CallObserver, []string{messageKey})
	skills.record(need.CallObserver, []string{messageKey})
	equipped := agentcontract.EquippedTools{
		SelectedTools:   []agentcontract.SelectedTool{},
		SelectedSkills:  []agentcontract.SelectedSkill{},
		UnexaminedCount: len(tools.unexamined) + len(skills.unexamined),
	}
	for _, entry := range tools.likelyEntries(messageKey) {
		equipped.SelectedTools = append(equipped.SelectedTools, agentcontract.SelectedTool{Name: entry.Name, Description: firstSentenceOf(entry.Description)})
	}
	for _, entry := range skills.likelyEntries(messageKey) {
		equipped.SelectedSkills = append(equipped.SelectedSkills, agentcontract.SelectedSkill{Name: entry.Name, Description: firstSentenceOf(entry.Description)})
	}
	if len(equipped.SelectedTools) == 0 && len(equipped.SelectedSkills) == 0 {
		return equipped, errors.Join(firstCallError(tools.calls), firstCallError(skills.calls))
	}
	return equipped, nil
}

func firstSentenceOf(description string) string {
	summary := strings.TrimSpace(description)
	if sentenceEnd := strings.IndexAny(summary, ".;\n"); sentenceEnd > 0 {
		summary = summary[:sentenceEnd]
	}
	return strings.TrimSpace(summary)
}
