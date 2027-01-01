package intake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type catalogAnsweringModel struct {
	probabilityByName map[string]float64
	failsWhenAsked    string

	mutex             sync.Mutex
	inFlightCount     int
	peakInFlightCount int
	requests          []model.DecisionRequest
}

func (decisionModel *catalogAnsweringModel) Decide(_ context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	decisionModel.mutex.Lock()
	decisionModel.requests = append(decisionModel.requests, request)
	decisionModel.inFlightCount++
	decisionModel.peakInFlightCount = max(decisionModel.peakInFlightCount, decisionModel.inFlightCount)
	decisionModel.mutex.Unlock()
	time.Sleep(time.Millisecond)
	defer func() {
		decisionModel.mutex.Lock()
		decisionModel.inFlightCount--
		decisionModel.mutex.Unlock()
	}()
	state := request.State.(decisionState)
	if decisionModel.failsWhenAsked != "" && describesEntry(state, decisionModel.failsWhenAsked) {
		return model.DecisionResponse{}, context.DeadlineExceeded
	}
	answers := map[string]model.DecisionAnswer{}
	for questionName := range request.Questions {
		answers[questionName] = model.DecisionAnswer{Type: model.DecisionQuestionTypeNoul, Noul: decisionModel.probabilityOf(questionName, state)}
	}
	return model.DecisionResponse{Answers: answers}, nil
}

func describesEntry(state decisionState, name string) bool {
	isIn := func(entries []catalogEntry) bool {
		return slices.ContainsFunc(entries, func(entry catalogEntry) bool { return entry.Name == name })
	}
	return isIn(state.Catalog) || slices.ContainsFunc(state.Shelves, func(shelf catalogShelf) bool { return isIn(shelf.entries) })
}

func (decisionModel *catalogAnsweringModel) probabilityOf(questionName string, state decisionState) float64 {
	for _, shelf := range state.Shelves {
		if strings.HasSuffix(questionName, "."+agentcontract.IntakeQuestionPrefixShelf+shelf.Name) {
			return decisionModel.likeliestOn(shelf)
		}
	}
	for name, probability := range decisionModel.probabilityByName {
		if strings.HasSuffix(questionName, "."+name) {
			return probability
		}
	}
	return 0
}

func (decisionModel *catalogAnsweringModel) likeliestOn(shelf catalogShelf) float64 {
	likeliest := 0.0
	for _, entry := range shelf.entries {
		likeliest = max(likeliest, decisionModel.probabilityByName[entry.Name])
	}
	return likeliest
}

func chosenFrom(decisionModel model.DecisionModel, subject catalogSubject, entries []catalogEntry) catalogChoice {
	return NewDecisionPlanner(decisionModel, nil).choose(context.Background(), addressedDecisionRequest("경쟁사 자료 찾아서 정리해줘"), subject, entries)
}

func syntheticEntries(sourceCount int, entriesPerSource int) []catalogEntry {
	entries := []catalogEntry{}
	for source := range sourceCount {
		for index := range entriesPerSource {
			entries = append(entries, newCatalogEntry(fmt.Sprintf("source_%d_entry_%d", source, index), strings.Repeat("what this does. ", 3+source), fmt.Sprintf("source_%d", source)))
		}
	}
	return entries
}

func TestACatalogOfThousandsIsChosenFromInAHandfulOfRequests(t *testing.T) {
	entries := syntheticEntries(250, 20)
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"source_0_entry_0": 0.91, "source_249_entry_19": 0.77}}

	choice := chosenFrom(decisionModel, skillCatalog, entries)

	if names := strings.Join(choice.likelyNames("m1"), ","); names != "source_0_entry_0,source_249_entry_19" {
		t.Fatalf("expected what fits from both ends of the catalog, got %s", names)
	}
	if choice.shelfCount != 250 || choice.openShelfCount != 2 {
		t.Fatalf("expected the two shelves that hold something to be opened, got %d of %d", choice.openShelfCount, choice.shelfCount)
	}
	if wholeCatalogRequests := len(catalogQuestionnaire{request: addressedDecisionRequest("무엇이든"), messageKeys: []string{"m1"}, subject: skillCatalog}.entryRequests(entries)); len(decisionModel.requests)*3 > wholeCatalogRequests {
		t.Fatalf("expected far fewer requests than the %d that ask about every entry, got %d", wholeCatalogRequests, len(decisionModel.requests))
	}
	if decisionModel.peakInFlightCount > maxConcurrentDecisionRequestCount {
		t.Fatalf("expected at most %d requests at once, got %d", maxConcurrentDecisionRequestCount, decisionModel.peakInFlightCount)
	}
}

func TestEveryRequestFitsTheBudgetAndAsksOnlyAboutWhatItDescribes(t *testing.T) {
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"source_3_entry_7": 0.9}}

	chosenFrom(decisionModel, toolCatalog, append(syntheticEntries(120, 20), entriesOfOneSource("everything", 400)...))

	for _, request := range decisionModel.requests {
		if byteCount := decisionRequestByteCount(request); byteCount > decisionRequestByteBudget {
			t.Fatalf("expected every request within %d bytes, got %d", decisionRequestByteBudget, byteCount)
		}
		state := request.State.(decisionState)
		if len(request.Questions) != len(state.Catalog)+len(state.Shelves) {
			t.Fatalf("expected one question for each of the %d things described, got %d", len(state.Catalog)+len(state.Shelves), len(request.Questions))
		}
	}
}

func TestASmallCatalogIsAskedAboutEntryByEntry(t *testing.T) {
	entries := syntheticEntries(4, 5)
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"source_1_entry_1": 0.44, "source_2_entry_2": likelyEntryProbabilityThreshold, "source_3_entry_3": likelyEntryProbabilityThreshold - 0.01}}

	choice := chosenFrom(decisionModel, skillCatalog, entries)

	if choice.shelfCount != 0 || len(decisionModel.requests) != 1 {
		t.Fatalf("expected one request and no shelves, got %d requests over %d shelves", len(decisionModel.requests), choice.shelfCount)
	}
	if names := strings.Join(choice.likelyNames("m1"), ","); names != "source_1_entry_1,source_2_entry_2" {
		t.Fatalf("expected everything at or above the threshold, likeliest first, got %s", names)
	}
}

func entriesOfOneSource(sourceName string, count int) []catalogEntry {
	entries := []catalogEntry{}
	for index := range count {
		entries = append(entries, newCatalogEntry(fmt.Sprintf("%s_entry_%d", sourceName, index), strings.Repeat("what this does. ", 12), sourceName))
	}
	return entries
}

func TestASourceIsOneShelfWholeOrOnNoShelfAtAll(t *testing.T) {
	entries := append(syntheticEntries(30, 12), entriesOfOneSource("everything", 400)...)

	shelves, unshelved := shelvesOf(entries)

	placedCount := len(unshelved)
	for _, shelf := range shelves {
		placedCount += len(shelf.entries)
		if len(shelf.entries) != 12 || slices.ContainsFunc(shelf.entries, func(entry catalogEntry) bool { return entry.sourceName != shelf.entries[0].sourceName }) {
			t.Fatalf("a shelf is passed over as one thing, so it has to be one: %s holds %v", shelf.Name, shelf.Contents)
		}
	}
	if len(shelves) != 30 || placedCount != len(entries) {
		t.Fatalf("expected a shelf for each of 30 sources and every entry somewhere, got %d shelves and %d of %d entries", len(shelves), placedCount, len(entries))
	}
	if slices.ContainsFunc(unshelved, func(entry catalogEntry) bool { return entry.sourceName != "everything" }) {
		t.Fatal("expected only the source too large to take in at a glance to be left off the shelves")
	}
}

func TestEverythingInASourceTooLargeForAShelfIsAskedAboutByItself(t *testing.T) {
	entries := append(syntheticEntries(60, 20), entriesOfOneSource("everything", 2000)...)
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"everything_entry_1234": 0.9, "source_3_entry_7": 0.8}}

	choice := chosenFrom(decisionModel, skillCatalog, entries)

	if names := strings.Join(choice.likelyNames("m1"), ","); names != "everything_entry_1234,source_3_entry_7" {
		t.Fatalf("expected what fits from the large source and from a shelf, got %q", names)
	}
	askedCount := 0
	for _, request := range decisionModel.requests {
		askedCount += len(request.State.(decisionState).Catalog)
	}
	if askedCount != 2000+20 {
		t.Fatalf("expected every entry of the large source and of the one open shelf to be asked about once, got %d", askedCount)
	}
}

func TestShelvesDoNotDependOnTheOrderEntriesArriveIn(t *testing.T) {
	entries := append(syntheticEntries(6, 20), entriesOfOneSource("everything", 200)...)
	reversed := slices.Clone(entries)
	slices.Reverse(reversed)

	shelves, unshelved := shelvesOf(entries)
	reversedShelves, reversedUnshelved := shelvesOf(reversed)

	if documentOf(t, shelves) != documentOf(t, reversedShelves) || documentOf(t, unshelved) != documentOf(t, reversedUnshelved) {
		t.Fatal("expected the same shelves whatever order the catalog was registered in")
	}
}

func documentOf(t *testing.T, value any) string {
	t.Helper()
	document, errorValue := json.Marshal(value)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return string(document)
}

func TestOneFailedRequestCostsOnlyWhatItAskedAbout(t *testing.T) {
	entries := syntheticEntries(3, 200)
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"source_0_entry_0": 0.9, "source_2_entry_199": 0.9}, failsWhenAsked: "source_2_entry_199"}

	choice := chosenFrom(decisionModel, skillCatalog, entries)

	if len(decisionModel.requests) < 2 {
		t.Fatalf("expected the catalog to take several requests, got %d", len(decisionModel.requests))
	}
	if names := strings.Join(choice.likelyNames("m1"), ","); names != "source_0_entry_0" {
		t.Fatalf("expected the requests that answered to keep their choice, got %q", names)
	}
	if record := choice.summary([]string{"m1"}); record.FailedRequestCount != 1 {
		t.Fatalf("expected the failure to be on the record, got %+v", record)
	}
	if !containsEntryNamed(choice.unexamined, "source_2_entry_199") || containsEntryNamed(choice.unexamined, "source_0_entry_0") {
		t.Fatalf("expected only what the failed request asked about to count as not looked at, got %d entries", len(choice.unexamined))
	}
}

func containsEntryNamed(entries []catalogEntry, name string) bool {
	return slices.ContainsFunc(entries, func(entry catalogEntry) bool { return entry.Name == name })
}

func TestEverythingOnAShelfNobodyCouldAskAboutCountsAsNotLookedAt(t *testing.T) {
	entries := syntheticEntries(250, 20)
	decisionModel := &catalogAnsweringModel{probabilityByName: map[string]float64{"source_0_entry_0": 0.9}, failsWhenAsked: "source_249_entry_19"}

	choice := chosenFrom(decisionModel, skillCatalog, entries)

	if names := strings.Join(choice.likelyNames("m1"), ","); names != "source_0_entry_0" {
		t.Fatalf("expected the shelves that answered to keep their choice, got %q", names)
	}
	if !containsEntryNamed(choice.unexamined, "source_249_entry_19") || len(choice.unexamined) >= len(entries) {
		t.Fatalf("a closed shelf and a shelf nobody could ask about are different answers, got %d entries not looked at", len(choice.unexamined))
	}
}

func TestEquipSaysHowMuchItCouldNotLookAt(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.ToolProbabilities = map[string]float64{"event_list": 0.94}
	request := catalogTurnRequest("")

	equipped, errorValue := NewDecisionPlanner(&skillFailingModel{DecisionModel: intaketest.NewDecisionModel(outcome)}, nil).Equip(context.Background(), agentcontract.ToolSelectionNeed{
		Need:            "이번 주 회의 일정을 읽는다",
		ToolSet:         request.ToolSet,
		AvailableSkills: request.AvailableSkills,
	})

	if errorValue != nil || len(equipped.SelectedTools) != 1 {
		t.Fatalf("expected the tools that were found, got %+v, %v", equipped, errorValue)
	}
	if equipped.UnexaminedCount != len(request.AvailableSkills) {
		t.Fatalf("finding a tool must not hide that the skills were never looked at, got %d", equipped.UnexaminedCount)
	}
}

type skillFailingModel struct{ *intaketest.DecisionModel }

func (decisionModel *skillFailingModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if asksAbout(request, skillCatalog) {
		return model.DecisionResponse{}, context.DeadlineExceeded
	}
	return decisionModel.DecisionModel.Decide(ctx, request)
}

func TestALongDescriptionIsClippedOnARuneBoundaryAndCounted(t *testing.T) {
	longDescription := strings.Repeat("긴 설명이다. ", 400)

	entry := newCatalogEntry("task_add", longDescription, "internkim")

	if !entry.isClipped || len(entry.Description) > entryDescriptionByteLimit || !strings.HasPrefix(longDescription, entry.Description) {
		t.Fatalf("expected a clip of at most %d bytes that starts the original, got %d bytes", entryDescriptionByteLimit, len(entry.Description))
	}
	if short := newCatalogEntry("task_add", "Add a task.", "internkim"); short.isClipped || short.Description != "Add a task." {
		t.Fatalf("expected a normal description whole, got %+v", short)
	}
}

func TestEveryEntryQuestionNamesTheLookalikeItMustRefuse(t *testing.T) {
	for _, subject := range []catalogSubject{toolCatalog, skillCatalog} {
		question := subject.decisionQuestion("anything")
		criteria, isPair := question.Criteria.(map[string]string)
		if !isPair || strings.TrimSpace(criteria["true"]) == "" || strings.TrimSpace(criteria["false"]) == "" {
			t.Fatalf("expected the %s question to say what true and false mean, got %#v", subject.catalogName, question.Criteria)
		}
	}
}

func catalogTurnRequest(work agentcontract.Work) turnclassification.IntakeDecisionRequest {
	request := addressedDecisionRequest("모레 서울 날씨 어때?")
	request.ToolSet = newTestToolSet([]string{"event_list", "message_send", "web_search"})
	request.DecidedWork = work
	request.AvailableSkills = []agentcontract.SkillInstruction{
		{Name: "weather", Description: "Look up current and date-specific weather.", Prompt: "THE WHOLE TEXT OF THE SKILL"},
		{Name: "mail", Description: "Read, search and send email."},
	}
	return request
}

func TestATurnCarriesTheToolsAndSkillsItsWorkWillLikelyNeed(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.InitialToolNames = nil
	outcome.TurnDecision.InitialSkillNames = []string{"weather"}
	outcome.ToolProbabilities = map[string]float64{"event_list": 0.94, "message_send": 0.44, "web_search": 0.04}
	callLedger := &llmcalls.IntakeCallLedger{SchemaNames: llmcalls.IntakeSchemaNames}

	decisions, errorValue := NewDecisionPlanner(intaketest.NewDecisionModel(outcome), nil).Decide(context.Background(), catalogTurnRequest(agentcontract.WorkNormal), callLedger)
	if errorValue != nil {
		t.Fatal(errorValue)
	}

	fields := decisions.Messages[0].TurnFields
	if strings.Join(fields.InitialToolNames, ",") != "event_list,message_send" || strings.Join(fields.InitialSkillNames, ",") != "weather" {
		t.Fatalf("expected the likely tools and the likely skill, got %v and %v", fields.InitialToolNames, fields.InitialSkillNames)
	}
	if record := recordedChoice(callLedger, toolCatalog); record == nil || record.Probabilities["m1.message_send"] != 0.44 || record.CandidateCount != 3 {
		t.Fatalf("expected the probabilities behind the tools on the record, got %+v", record)
	}
	if record := recordedChoice(callLedger, skillCatalog); record == nil || strings.Join(record.SelectedNames, ",") != "m1.weather" {
		t.Fatalf("expected the chosen skill on the record, got %+v", record)
	}
}

func recordedChoice(callLedger *llmcalls.IntakeCallLedger, subject catalogSubject) *agentcontract.CatalogChoiceRecord {
	for _, record := range callLedger.Records {
		if record.CatalogChoice != nil && record.CatalogChoice.Catalog == subject.catalogName {
			return record.CatalogChoice
		}
	}
	return nil
}

func TestOnlyWorkIsGivenToolsWhileAQuestionIsStillGivenSkills(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		route          agentcontract.TurnRoute
		classification agentcontract.IntakeClassification
		startsWork     bool
	}{
		{name: "start_task", route: agentcontract.TurnRouteStartTask, classification: agentcontract.IntakeClassificationBoundedTask, startsWork: true},
		{name: "continue_task", route: agentcontract.TurnRouteContinueTask, classification: agentcontract.IntakeClassificationBoundedTask, startsWork: true},
		{name: "an answer that needs a tool", route: agentcontract.TurnRouteAnswerQuestion, classification: agentcontract.IntakeClassificationBoundedTask, startsWork: true},
		{name: "answer_question", route: agentcontract.TurnRouteAnswerQuestion, classification: agentcontract.IntakeClassificationQuickReply},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			outcome := startTaskOutcome()
			outcome.TurnDecision.Route = testCase.route
			outcome.TurnDecision.Classification = testCase.classification
			outcome.TurnDecision.InitialToolNames = []string{"web_search"}
			outcome.TurnDecision.InitialSkillNames = []string{"weather"}

			decisions, errorValue := NewDecisionPlanner(intaketest.NewDecisionModel(outcome), nil).Decide(context.Background(), catalogTurnRequest(""), nil)
			if errorValue != nil {
				t.Fatal(errorValue)
			}

			fields := decisions.Messages[0].TurnFields
			if hasTools := len(fields.InitialToolNames) > 0; hasTools != testCase.startsWork {
				t.Fatalf("expected tools only for work, got %v", fields.InitialToolNames)
			}
			if strings.Join(fields.InitialSkillNames, ",") != "weather" {
				t.Fatalf("how the company does a thing is asked as often as it is ordered, got %v", fields.InitialSkillNames)
			}
		})
	}
}

type intakeWaitingOnToolsModel struct {
	*intaketest.DecisionModel
	toolsAsked chan struct{}
	once       sync.Once
}

func (decisionModel *intakeWaitingOnToolsModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if asksAbout(request, toolCatalog) {
		decisionModel.once.Do(func() { close(decisionModel.toolsAsked) })
		return decisionModel.DecisionModel.Decide(ctx, request)
	}
	select {
	case <-decisionModel.toolsAsked:
		return decisionModel.DecisionModel.Decide(ctx, request)
	case <-time.After(3 * time.Second):
		return model.DecisionResponse{}, errors.New("the intake was decided before the tools were asked about")
	}
}

func asksAbout(request model.DecisionRequest, subject catalogSubject) bool {
	for questionName := range request.Questions {
		if strings.Contains(questionName, "."+subject.ofEntry.prefix) {
			return true
		}
	}
	return false
}

func TestATurnTheGatewayFoundWorkInAsksForItsToolsBesideTheIntake(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.InitialToolNames = []string{"event_list"}
	decisionModel := &intakeWaitingOnToolsModel{DecisionModel: intaketest.NewDecisionModel(outcome), toolsAsked: make(chan struct{})}

	decisions, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), catalogTurnRequest(agentcontract.WorkNormal), nil)
	if errorValue != nil {
		t.Fatalf("choosing tools reads nothing the intake decides, so asking after the intake only adds its wait: %v", errorValue)
	}
	if !containsString(decisions.Messages[0].TurnFields.InitialToolNames, "event_list") {
		t.Fatalf("expected the tool the turn needs, got %v", decisions.Messages[0].TurnFields.InitialToolNames)
	}
}

func TestATurnNobodyFoundWorkInAsksForToolsOnlyOnceTheIntakeSaysItStartsWork(t *testing.T) {
	decisionModel := intaketest.NewDecisionModel(startTaskOutcome())
	request := catalogTurnRequest("")
	request.AvailableSkills = nil

	if _, errorValue := NewDecisionPlanner(decisionModel, nil).Decide(context.Background(), request, nil); errorValue != nil {
		t.Fatal(errorValue)
	}

	requests := decisionModel.Requests()
	if len(requests) != 2 || asksAbout(requests[0], toolCatalog) || !asksAbout(requests[1], toolCatalog) {
		t.Fatalf("expected the intake and then the tools, got %d requests", len(requests))
	}
}

func TestAFailedChoiceStartsTheTaskEmptyHandedAndSaysSoOnTheLedger(t *testing.T) {
	outcome := startTaskOutcome()
	callLedger := &llmcalls.IntakeCallLedger{SchemaNames: llmcalls.IntakeSchemaNames}

	decisions, errorValue := NewDecisionPlanner(&catalogFailingModel{DecisionModel: intaketest.NewDecisionModel(outcome)}, nil).Decide(context.Background(), catalogTurnRequest(agentcontract.WorkNormal), callLedger)

	if errorValue != nil {
		t.Fatalf("expected a failed choice to leave the task startable: %v", errorValue)
	}
	if fields := decisions.Messages[0].TurnFields; len(fields.InitialToolNames) != 0 || len(fields.InitialSkillNames) != 0 {
		t.Fatalf("expected nothing chosen, got %v and %v", fields.InitialToolNames, fields.InitialSkillNames)
	}
	if record := recordedChoice(callLedger, toolCatalog); record == nil || record.FailedRequestCount != 1 {
		t.Fatalf("expected the failed request on the record, got %+v", record)
	}
}

type catalogFailingModel struct{ *intaketest.DecisionModel }

func (decisionModel *catalogFailingModel) Decide(ctx context.Context, request model.DecisionRequest) (model.DecisionResponse, error) {
	if asksAbout(request, toolCatalog) || asksAbout(request, skillCatalog) {
		return model.DecisionResponse{}, context.DeadlineExceeded
	}
	return decisionModel.DecisionModel.Decide(ctx, request)
}

func TestEquipFindsToolsAndSkillsForOneNeed(t *testing.T) {
	outcome := startTaskOutcome()
	outcome.TurnDecision.InitialSkillNames = []string{"weather"}
	outcome.ToolProbabilities = map[string]float64{"event_list": 0.94, "message_send": 0.44, "web_search": 0.01}
	callLedger := &llmcalls.IntakeCallLedger{SchemaNames: llmcalls.IntakeSchemaNames}
	request := catalogTurnRequest("")

	equipped, errorValue := NewDecisionPlanner(intaketest.NewDecisionModel(outcome), nil).Equip(context.Background(), agentcontract.ToolSelectionNeed{
		Need:            "이번 주 회의 일정을 읽는다",
		ToolSet:         request.ToolSet,
		AvailableSkills: request.AvailableSkills,
		CallObserver:    callLedger.Observe,
	})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if equipped.UnexaminedCount != 0 || len(equipped.SelectedTools) != 2 || equipped.SelectedTools[0].Name != "event_list" || len(equipped.SelectedSkills) != 1 || equipped.SelectedSkills[0].Name != "weather" {
		t.Fatalf("expected both likely tools, likeliest first, and the likely skill, got %+v", equipped)
	}
	if recordedChoice(callLedger, toolCatalog) == nil || recordedChoice(callLedger, skillCatalog) == nil {
		t.Fatal("expected both choices on the record")
	}
}

func TestEquipSaysWhyItFoundNothingWhenTheModelCouldNotAnswer(t *testing.T) {
	request := catalogTurnRequest("")

	_, errorValue := NewDecisionPlanner(&catalogFailingModel{}, nil).Equip(context.Background(), agentcontract.ToolSelectionNeed{Need: "일정을 읽는다", ToolSet: request.ToolSet})

	if !errors.Is(errorValue, context.DeadlineExceeded) {
		t.Fatalf("nothing found and nothing asked are different answers, got %v", errorValue)
	}
}

func TestTheToolsAlwaysInHandAreNeverAskedAbout(t *testing.T) {
	request := addressedDecisionRequest("워크스페이스 파일 정리해서 결과 알려줘")
	request.ToolSet = newTestToolSet(append(testBuiltInToolNames(), "task_add", "message_send"))

	names := []string{}
	for _, entry := range toolEntriesOf(request) {
		names = append(names, entry.Name)
	}

	if strings.Join(names, ",") != "message_send,task_add" {
		t.Fatalf("expected only the tools the turn does not already hold, got %v", names)
	}
}

func TestTheLedgerKeepsNoSkillText(t *testing.T) {
	if input := string(decisionInput(catalogTurnRequest(""))); strings.Contains(input, "THE WHOLE TEXT OF THE SKILL") || !strings.Contains(input, "weather") {
		t.Fatalf("thousands of skills cannot each leave their whole text on every intake record, got %s", input)
	}
}

func TestTheRouterReadsToolNamesWhileTheyFitAndTheirGroupsWhenTheyDoNot(t *testing.T) {
	request := addressedDecisionRequest("경쟁사 자료 찾아서 정리해줘")
	request.ToolSet = groupedToolSet(2, 5)
	if callable := buildRouterState(request).CallableTools; len(callable) != 10 {
		t.Fatalf("expected every name, got %v", callable)
	}
	request.ToolSet = groupedToolSet(20, 100)
	if callable := buildRouterState(request).CallableTools; len(callable) != 20 {
		t.Fatalf("expected one name for each group, got %d", len(callable))
	}
}

func groupedToolSet(groupCount int, toolsPerGroup int) *toolcontract.ToolSet {
	toolNames := []string{}
	for group := range groupCount {
		for index := range toolsPerGroup {
			toolNames = append(toolNames, fmt.Sprintf("group_%d_tool_%d", group, index))
		}
	}
	toolSet := toolcontract.NewToolSet(toolNames)
	toolSet.AllowTestReplacement()
	for index, toolName := range toolNames {
		definition := testToolDescriptor(toolName)
		definition.ProviderID = fmt.Sprintf("group_%d", index/toolsPerGroup)
		definition.Namespace = ""
		toolSet.RegisterBoundTool(toolcontract.BoundTool{
			Definition:   definition,
			Availability: toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityAvailable},
			Handler: func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
				return toolcontract.ToolResult{}, nil
			},
		})
	}
	return toolSet
}

func TestResolvingCallableToolsCostsInProportionToTheCatalog(t *testing.T) {
	smallCatalogBytes := bytesAllocatedToResolveCallableTools(groupedToolSet(15, 50))
	largeCatalogBytes := bytesAllocatedToResolveCallableTools(groupedToolSet(30, 50))

	if growth := float64(largeCatalogBytes) / float64(smallCatalogBytes); growth > 3 {
		t.Fatalf("expected twice the tools to cost about twice the memory, got %.1f times (%d bytes, then %d)", growth, smallCatalogBytes, largeCatalogBytes)
	}
}

func bytesAllocatedToResolveCallableTools(toolSet *toolcontract.ToolSet) uint64 {
	request := addressedDecisionRequest("경쟁사 자료 찾아서 정리해줘")
	request.ToolSet = toolSet
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	resolveCallableToolNames(request)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
