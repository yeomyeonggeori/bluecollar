package intake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	candidates := entries
	if len(questionnaire.entryRequests(entries)) > maxConcurrentDecisionRequestCount {
		candidates = planner.candidatesPastTheShelves(ctx, questionnaire, &choice)
	}
	choice.answers = planner.ask(ctx, questionnaire.entryRequests(candidates), &choice)
	for _, entry := range candidates {
		if _, isAnswered := questionnaire.likelihood(subject.ofEntry, entry.Name, choice.answers); !isAnswered {
			choice.unexamined = append(choice.unexamined, entry)
		}
	}
	return choice
}

func (planner DecisionPlanner) candidatesPastTheShelves(ctx context.Context, questionnaire catalogQuestionnaire, choice *catalogChoice) []catalogEntry {
	shelves, candidates := shelvesOf(choice.entries)
	answers := planner.ask(ctx, questionnaire.shelfRequests(shelves), choice)
	choice.shelfCount = len(shelves)
	for _, shelf := range shelves {
		likelihood, isAnswered := questionnaire.likelihood(choice.subject.ofShelf, shelf.Name, answers)
		if !isAnswered {
			choice.unexamined = append(choice.unexamined, shelf.entries...)
		}
		if likelihood >= openShelfProbabilityThreshold {
			choice.openShelfCount++
			candidates = append(candidates, shelf.entries...)
		}
	}
	return candidates
}

func (planner DecisionPlanner) ask(ctx context.Context, requests []model.DecisionRequest, choice *catalogChoice) map[string]model.DecisionAnswer {
	calls := planner.decideEveryRequest(ctx, requests)
	choice.calls = append(choice.calls, calls...)
	return mergedDecisionAnswers(calls)
}

func (questionnaire catalogQuestionnaire) entryRequests(entries []catalogEntry) []model.DecisionRequest {
	return requestsFilledWith(entries, func(asked []catalogEntry) model.DecisionRequest {
		state := buildDecisionState(questionnaire.request)
		state.Catalog = asked
		return questionnaire.requestAbout(questionnaire.subject.ofEntry, state, namesOf(asked, func(entry catalogEntry) string { return entry.Name }))
	})
}

func (questionnaire catalogQuestionnaire) shelfRequests(shelves []catalogShelf) []model.DecisionRequest {
	return requestsFilledWith(shelves, func(asked []catalogShelf) model.DecisionRequest {
		state := buildDecisionState(questionnaire.request)
		state.Shelves = asked
		return questionnaire.requestAbout(questionnaire.subject.ofShelf, state, namesOf(asked, func(shelf catalogShelf) string { return shelf.Name }))
	})
}

func (questionnaire catalogQuestionnaire) requestAbout(question catalogQuestion, state decisionState, names []string) model.DecisionRequest {
	state.LikelihoodGuidance = question.guidance
	questions := map[string]model.DecisionQuestion{}
	for _, messageKey := range questionnaire.messageKeys {
		about := newQuestionBuilder(questionnaire.request).about(messageKey)
		for _, name := range names {
			questions[question.key(messageKey, name)] = questionnaire.subject.decisionQuestion(about + fmt.Sprintf(question.inquiry, name))
		}
	}
	return model.DecisionRequest{State: state, Questions: questions}
}

func (questionnaire catalogQuestionnaire) likelihood(question catalogQuestion, name string, answers map[string]model.DecisionAnswer) (likelihood float64, isAnswered bool) {
	isAnswered = true
	for _, messageKey := range questionnaire.messageKeys {
		answer, hasAnswer := answers[question.key(messageKey, name)]
		likelihood, isAnswered = max(likelihood, answer.Noul), isAnswered && hasAnswer
	}
	return likelihood, isAnswered
}

func namesOf[Item any](items []Item, nameOf func(Item) string) []string {
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, nameOf(item))
	}
	return names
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
		if answer, isAnswered := choice.answers[choice.subject.ofEntry.key(messageKey, entry.Name)]; isAnswered {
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
