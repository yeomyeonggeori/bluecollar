package intake

import (
	"context"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/intake/intaketest"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
)

func enabledIntakeOptions() agentcontract.IntakeOptions {
	return agentcontract.IntakeOptions{IsEnabled: true}
}

func turnRouterWith(languageModel *sequenceLanguageModel, outcome intaketest.Outcome) TurnRouter {
	decisionPlanner := NewDecisionPlanner(intaketest.NewDecisionModel(outcome), nil)
	return NewTurnRouter(languageModel, decisionPlanner, enabledIntakeOptions())
}

func clarifyOutcome() intaketest.Outcome {
	return intaketest.Outcome{
		TurnDecision: turnclassification.TurnDecision{
			Route:              agentcontract.TurnRouteClarify,
			Classification:     agentcontract.IntakeClassificationNeedsConfirmation,
			TaskShape:          agentcontract.TaskShapeApprovalGatedTask,
			TaskLevel:          agentcontract.TaskLevelLow,
			DeliverableKind:    agentcontract.DeliverableKindNone,
			ResponseLanguage:   "ko",
			PriorTaskReference: agentcontract.PriorTaskReferenceNone,
		},
	}
}

func TestTurnRouterAsksAWorkRouteOnlyForItsAcceptanceContract(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"expectedResults":[{"id":"deck","type":"file","description":"초안 덱 파일 하나","required":true,"acceptanceHints":[".pptx"]}]}`,
	}}
	turnRouter := turnRouterWith(languageModel, startTaskOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "다음 주 발표자료 초안 만들어줘", ResponseLanguage: "ko"})
	if errorValue != nil {
		t.Fatalf("expected a routed turn: %v", errorValue)
	}

	if decision.Route != agentcontract.TurnRouteStartTask {
		t.Fatalf("expected the start_task route, got %q", decision.Route)
	}
	if len(decision.ExpectedResults) == 0 || decision.ExpectedResults[0].ID != "deck" {
		t.Fatalf("expected the acceptance contract to be written, got %+v", decision.ExpectedResults)
	}
	if len(languageModel.requests) != 1 {
		t.Fatalf("expected exactly one chat call for a work route, got %d", len(languageModel.requests))
	}
	schemaDocument := languageModel.requests[0].StructuredOutputSchema.Document
	for _, absentField := range []string{"userFacingReply", "clarificationQuestion", "\"route\"", "\"level\""} {
		if strings.Contains(schemaDocument, absentField) {
			t.Fatalf("expected %s to be gone from the acceptance schema, got %s", absentField, schemaDocument)
		}
	}
}

func TestTurnRouterAsksTheChatModelOnlyForTheWords(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"reason":"missing the deadline","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"언제까지 필요하세요?","clarificationOptions":[],"expectedResults":[]}`,
	}}
	turnRouter := turnRouterWith(languageModel, clarifyOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "보고서 하나 만들어줘", ResponseLanguage: "ko"})
	if errorValue != nil {
		t.Fatalf("expected a clarify turn: %v", errorValue)
	}

	if decision.ClarificationQuestion != "언제까지 필요하세요?" {
		t.Fatalf("expected the written clarification question, got %q", decision.ClarificationQuestion)
	}
	if decision.Route != agentcontract.TurnRouteClarify {
		t.Fatalf("expected the decided route to survive the words call, got %q", decision.Route)
	}
	if len(languageModel.requests) != 1 {
		t.Fatalf("expected exactly one chat call, got %d", len(languageModel.requests))
	}
	schemaDocument := languageModel.requests[0].StructuredOutputSchema.Document
	for _, closedField := range []string{"\"route\"", "\"classification\"", "\"level\"", "\"initialToolNames\""} {
		if strings.Contains(schemaDocument, closedField) {
			t.Fatalf("expected %s to be gone from the words schema", closedField)
		}
	}
	if !strings.Contains(schemaDocument, "clarificationQuestion") {
		t.Fatalf("expected the words schema to ask for the clarification question, got %s", schemaDocument)
	}
}

func TestTurnRouterHandsTheDecidedFieldsToTheWordsCallAsFacts(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"reason":"","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"어느 팀 기준으로 볼까요?","clarificationOptions":[],"expectedResults":[]}`,
	}}
	turnRouter := turnRouterWith(languageModel, clarifyOutcome())

	if _, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "정리해줘", ResponseLanguage: "ko"}); errorValue != nil {
		t.Fatalf("expected a clarify turn: %v", errorValue)
	}

	systemContent := ""
	for _, message := range languageModel.requests[0].Messages {
		if message.Role == "system" {
			systemContent += message.Content + "\n"
		}
	}
	if !strings.Contains(systemContent, string(agentcontract.TurnRouteClarify)) {
		t.Fatalf("expected the decided route to be handed over as a fact, got %s", systemContent)
	}
	if !strings.Contains(systemContent, string(agentcontract.TaskLevelLow)) {
		t.Fatalf("expected the decided level to be handed over as a fact, got %s", systemContent)
	}
}

func TestTurnRouterClarificationSchemaAddsOnlyTheDispositionField(t *testing.T) {
	clarificationSchema := clarificationTurnWordsSchema()
	if !strings.Contains(clarificationSchema, `"clarificationDisposition"`) || !strings.Contains(clarificationSchema, `"start_work"`) {
		t.Fatalf("expected a finite clarification disposition in the clarification schema, got %s", clarificationSchema)
	}
	if strings.Contains(turnWordsSchema(), `"clarificationDisposition"`) {
		t.Fatal("expected other words routes to keep their existing schema")
	}
}

func TestTurnRouterStartsWorkWhenVisibleContextAlreadyAnswersTheClarification(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"reason":"The requester already named both measures.","userFacingReply":"","clarificationDisposition":"start_work","clarificationQuestion":"","clarificationOptions":[],"expectedResults":[{"id":"comparison","type":"file","description":"A comparison of both requested measures","required":true,"acceptanceHints":["requested comparison"]}]}`,
	}}
	request := agentcontract.AgentRequest{
		Prompt:           "Use both measures.",
		ResponseLanguage: "en",
		VisibleContext: agentcontract.VisibleContext{Messages: []agentcontract.VisibleContextMessage{{
			Speaker: "Requester",
			Text:    "Compare monthly revenue and headcount, and show both as chart lines.",
		}}},
		ActiveGoal: agentcontract.ActiveGoal{TaskRunID: "goal-1", OriginalInstruction: "Compare monthly revenue and headcount."},
	}
	turnRouter := turnRouterWith(languageModel, clarifyOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), request)
	if errorValue != nil {
		t.Fatalf("expected enough visible context to start the work: %v", errorValue)
	}
	if decision.Route != agentcontract.TurnRouteStartTask || decision.Classification != agentcontract.IntakeClassificationBoundedTask || decision.TaskShape != agentcontract.TaskShapeMaintenanceTask {
		t.Fatalf("expected the proposal to become bounded work, got %+v", decision)
	}
	if decision.ClarificationQuestion != "" || len(decision.ClarificationOptions) != 0 || len(decision.ExpectedResults) != 1 || decision.ExpectedResults[0].ID != "comparison" {
		t.Fatalf("expected the question to clear while the requested outcome survives, got %+v", decision)
	}
	if len(languageModel.requests) != 1 {
		t.Fatalf("expected one words call, got %d", len(languageModel.requests))
	}
	systemContent := ""
	for _, message := range languageModel.requests[0].Messages {
		if message.Role == "system" {
			systemContent += message.Content + "\n"
		}
	}
	if !strings.Contains(systemContent, "Proposed decision") || !strings.Contains(systemContent, "Compare monthly revenue and headcount") || !strings.Contains(systemContent, "Compare monthly revenue and headcount.") {
		t.Fatalf("expected the proposal, visible context, and active goal to reach the words call, got %s", systemContent)
	}
}

func TestTurnRouterRepairsAnOldClarificationAnswerWithoutDisposition(t *testing.T) {
	oldAnswer := `{"reason":"","userFacingReply":"","clarificationQuestion":"null","clarificationOptions":[],"expectedResults":[]}`
	validAnswer := `{"reason":"A time period is missing.","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"Which period should I use?","clarificationOptions":[],"expectedResults":[]}`
	turnRouter, languageModel := routerWithAnswers([]string{oldAnswer, validAnswer}, []error{nil, nil}, clarifyOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "Create a report.", ResponseLanguage: "en"})
	if errorValue != nil {
		t.Fatalf("expected the old answer to be repaired: %v", errorValue)
	}
	if len(languageModel.requests) != 2 || decision.Route != agentcontract.TurnRouteClarify || decision.ClarificationQuestion != "Which period should I use?" {
		t.Fatalf("expected one repair to produce a real question, got %d calls and %+v", len(languageModel.requests), decision)
	}
}

func TestTurnRouterHandsAnEmptyAskQuestionToTheAgentLoopAfterOneRepair(t *testing.T) {
	oldAnswer := `{"reason":"","userFacingReply":"","clarificationQuestion":"null","clarificationOptions":[],"expectedResults":[]}`
	emptyAsk := `{"reason":"","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"","clarificationOptions":[],"expectedResults":[]}`
	turnRouter, languageModel := routerWithAnswers([]string{oldAnswer, emptyAsk}, []error{nil, nil}, clarifyOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "Create a report.", ResponseLanguage: "en"})
	if errorValue != nil {
		t.Fatalf("malformed clarification words must reach the agent loop: %v", errorValue)
	}
	if len(languageModel.requests) != 2 || decision.Route != agentcontract.TurnRouteStartTask || decision.RoutingFallbackReason == "" {
		t.Fatalf("expected one repair followed by the existing fallback, got %d calls and %+v", len(languageModel.requests), decision)
	}
	if decision.ClarificationQuestion != "" || strings.Contains(decision.UserFacingReply, "null") {
		t.Fatalf("a malformed placeholder must not be sent as a question, got %+v", decision)
	}
}

func TestTurnRouterCarriesTheImageIntoTheWordsCall(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{
		`{"reason":"","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"화이트보드의 어느 일정을 등록할까요?","clarificationOptions":[],"expectedResults":[]}`,
	}}
	turnRouter := turnRouterWith(languageModel, clarifyOutcome())

	request := agentcontract.AgentRequest{
		Prompt:           "이거 뭐라고 적혀 있어?",
		ResponseLanguage: "ko",
		InputParts: []agentcontract.AgentPart{{
			Type:  agentcontract.AgentPartTypeImage,
			Image: &agentcontract.AgentImagePart{MimeType: "image/png", Filename: "board.png", DataBase64: "aGVsbG8="},
		}},
	}
	if _, errorValue := turnRouter.Plan(context.Background(), request); errorValue != nil {
		t.Fatalf("expected an answered turn: %v", errorValue)
	}

	userMessage := languageModel.requests[0].Messages[len(languageModel.requests[0].Messages)-1]
	hasImagePart := false
	for _, part := range userMessage.Parts {
		if part.Type == "image" && part.DataBase64 == "aGVsbG8=" {
			hasImagePart = true
		}
	}
	if !hasImagePart {
		t.Fatalf("expected the image itself in the words call, got %+v", userMessage.Parts)
	}
}

func systemMessagesAboutAFiring(messages []model.Message) []string {
	firingMessages := []string{}
	for _, message := range messages {
		if message.Role == "system" && strings.Contains(message.Content, agentcontract.ScheduledRunReading) {
			firingMessages = append(firingMessages, message.Content)
		}
	}
	return firingMessages
}

func TestTheWordsCallIsToldTheMessageIsAFiring(t *testing.T) {
	request := agentcontract.AgentRequest{
		Prompt:           "매일 이 시간에 주간 보고 알림을 보내줘.",
		ResponseLanguage: "ko",
		ScheduledRun: agentcontract.ScheduledRunContext{
			ScheduleID:   "schedule-1",
			Name:         "주간 보고 알림",
			Kind:         "cron",
			Cadence:      "매일 22:08",
			OccurrenceAt: "2026-09-18T22:08:00Z",
		},
	}

	firingMessages := systemMessagesAboutAFiring(TurnRouter{}.buildWordsMessages(request, startTaskOutcome().TurnDecision, "system prompt"))
	if len(firingMessages) != 1 {
		t.Fatalf("expected exactly one system message about the firing, got %d", len(firingMessages))
	}
	if !strings.Contains(firingMessages[0], "schedule-1") {
		t.Fatalf("expected the firing message to carry the schedule, got %q", firingMessages[0])
	}
}

func TestTheWordsCallSaysNothingAboutAFiringWithoutOne(t *testing.T) {
	request := agentcontract.AgentRequest{Prompt: "주간 보고 알림 보내줘", ResponseLanguage: "ko"}

	firingMessages := systemMessagesAboutAFiring(TurnRouter{}.buildWordsMessages(request, startTaskOutcome().TurnDecision, "system prompt"))
	if len(firingMessages) != 0 {
		t.Fatalf("expected no system message about a firing, got %d", len(firingMessages))
	}
}

func TestTurnRouterFailsWhenTheDecisionCallFails(t *testing.T) {
	turnRouter := NewTurnRouter(&sequenceLanguageModel{}, DecisionPlanner{}, enabledIntakeOptions())

	_, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "안녕"})
	if errorValue == nil {
		t.Fatal("expected the turn to fail when nothing can decide it")
	}
	if !strings.Contains(errorValue.Error(), ErrDecisionModelUnavailable.Error()) {
		t.Fatalf("expected the decision failure to survive, got %v", errorValue)
	}
}

func TestTurnRouterDecidesWithTheFilesAttachedToTheMessage(t *testing.T) {
	csvPart := agentcontract.AgentPart{Type: agentcontract.AgentPartTypeFile, File: &agentcontract.AgentFilePart{Filename: "판매실적_2026.csv", ContentType: "text/csv", SizeBytes: 4791}}

	decisionRequest := TurnRequestDecisionRequest(agentcontract.AgentRequest{Prompt: "첨부한 판매 실적 CSV로 엑셀 파일 만들어줘", InputParts: []agentcontract.AgentPart{csvPart}})

	attachments := decisionRequest.Messages[0].Attachments
	if len(attachments) != 1 || attachments[0].FileName != "판매실적_2026.csv" || attachments[0].Kind != "file" {
		t.Fatalf("expected the router to be told about the attached CSV, got %+v", attachments)
	}
}

func TestTurnRequestDecisionRequestUsesFormalRequesterNameWithoutCallingName(t *testing.T) {
	decisionRequest := TurnRequestDecisionRequest(agentcontract.AgentRequest{RequesterIdentity: agentcontract.RequesterIdentity{RequesterName: "Example Requester"}})

	if decisionRequest.Messages[0].SenderName != "Example Requester" {
		t.Fatalf("expected the formal requester name as sender name, got %+v", decisionRequest.Messages[0])
	}
}

type answeringLanguageModel struct {
	sequenceLanguageModel
	answers []string
	errors  []error
}

func (languageModel *answeringLanguageModel) GenerateStructuredResponse(_ context.Context, request model.StructuredResponseRequest) (model.StructuredResponse, error) {
	languageModel.requests = append(languageModel.requests, request)
	index := len(languageModel.requests) - 1
	if languageModel.errors[index] != nil {
		return model.StructuredResponse{}, languageModel.errors[index]
	}
	return model.StructuredResponse{Content: languageModel.answers[index]}, nil
}

type proseAnswerError struct{}

func (proseAnswerError) Error() string {
	return "model answered stop with prose instead of calling the schema it was given"
}

func (proseAnswerError) StructuredOutputCorrection() (model.StructuredOutputCorrection, bool) {
	return model.StructuredOutputCorrection{Code: "provider_response_invalid", Diagnostic: model.StructuredOutputDiagnostic{Category: model.StructuredOutputDiagnosticToolCallContract}}, true
}

func routerWithAnswers(answers []string, errorValues []error, outcome intaketest.Outcome) (TurnRouter, *answeringLanguageModel) {
	languageModel := &answeringLanguageModel{answers: answers, errors: errorValues}
	decisionPlanner := NewDecisionPlanner(intaketest.NewDecisionModel(outcome), nil)
	return NewTurnRouter(languageModel, decisionPlanner, enabledIntakeOptions()), languageModel
}

func TestTurnRouterAsksOnceMoreWhenTheWordsAreNotTheSchemasObject(t *testing.T) {
	turnRouter, languageModel := routerWithAnswers(
		[]string{"", `{"reason":"r","userFacingReply":"","clarificationDisposition":"ask","clarificationQuestion":"어느 분기인가요?","clarificationOptions":[],"expectedResults":[]}`},
		[]error{proseAnswerError{}, nil},
		clarifyOutcome(),
	)

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "매출 보고서 만들어줘", ResponseLanguage: "ko"})

	if errorValue != nil {
		t.Fatalf("expected the repaired words to route the turn: %v", errorValue)
	}
	if len(languageModel.requests) != 2 || decision.Route != agentcontract.TurnRouteClarify || decision.ClarificationQuestion == "" {
		t.Fatalf("expected one repair to keep the clarify route, got %d calls and %+v", len(languageModel.requests), decision)
	}
	if decision.RoutingFallbackReason != "" {
		t.Fatalf("a repaired answer is no fallback, got %q", decision.RoutingFallbackReason)
	}
}

func TestTurnRouterHandsTheTurnToTheAgentLoopWhenTheWordsStayMalformed(t *testing.T) {
	turnRouter, languageModel := routerWithAnswers([]string{"", ""}, []error{proseAnswerError{}, proseAnswerError{}}, clarifyOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "매출 보고서 만들어줘", ResponseLanguage: "ko"})

	if errorValue != nil {
		t.Fatalf("a router formatting error must never fail the turn: %v", errorValue)
	}
	if len(languageModel.requests) != 2 {
		t.Fatalf("expected the first call and exactly one repair, got %d", len(languageModel.requests))
	}
	if decision.Route != agentcontract.TurnRouteStartTask || decision.Classification != agentcontract.IntakeClassificationBoundedTask {
		t.Fatalf("expected the default route that lets the agent loop answer in its own words, got %+v", decision)
	}
	if decision.UserFacingReply != "" || decision.ClarificationQuestion != "" {
		t.Fatalf("the runtime must not write the requester's words, got %+v", decision)
	}
	if !strings.Contains(decision.RoutingFallbackReason, "prose") {
		t.Fatalf("a fallback must stay loud and say why, got %q", decision.RoutingFallbackReason)
	}
}

func TestTurnRouterStartsTheWorkWithoutAContractWhenTheContractStaysMalformed(t *testing.T) {
	turnRouter, _ := routerWithAnswers([]string{"", ""}, []error{proseAnswerError{}, proseAnswerError{}}, startTaskOutcome())

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "다음 주 발표자료 초안 만들어줘", ResponseLanguage: "ko"})

	if errorValue != nil {
		t.Fatalf("a router formatting error must never fail the turn: %v", errorValue)
	}
	if decision.Route != agentcontract.TurnRouteStartTask || len(decision.ExpectedResults) != 0 || decision.RoutingFallbackReason == "" {
		t.Fatalf("expected the work to start with no contract and a stated reason, got %+v", decision)
	}
}

func TestTurnRouterStillFailsWhenTheWordsCallIsCancelled(t *testing.T) {
	turnRouter, _ := routerWithAnswers([]string{""}, []error{context.Canceled}, clarifyOutcome())

	_, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "매출 보고서 만들어줘", ResponseLanguage: "ko"})

	if errorValue == nil {
		t.Fatal("an unreachable model is not a formatting error and must still surface")
	}
}

func TestEveryWordsCallAPersonReadsIsToldToNameThingsTheWayThePersonKnowsThem(t *testing.T) {
	writers := map[string]string{
		"the words for an answer or a refusal": turnWordsSystemPrompt,
		"the clarification question":           clarificationWordsSystemPrompt,
	}
	for writer, prompt := range writers {
		if !strings.Contains(prompt, agentcontract.PeopleReadWhatTheyRecognize) {
			t.Errorf("%s is not told to name things the way the person knows them", writer)
		}
	}
}

func TestAQuickReplyIsLeftToTheAgentWithoutTheRouterWritingIt(t *testing.T) {
	languageModel := &sequenceLanguageModel{}
	outcome := clarifyOutcome()
	outcome.TurnDecision.Route = agentcontract.TurnRouteAnswerQuestion
	outcome.TurnDecision.Classification = agentcontract.IntakeClassificationQuickReply
	outcome.TurnDecision.TaskShape = agentcontract.TaskShapeImmediateReply
	turnRouter := turnRouterWith(languageModel, outcome)

	decision, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "크리스마스까지 며칠 남았어?", ResponseLanguage: "ko"})

	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(languageModel.requests) != 0 {
		t.Fatalf("the agent answers a quick reply in its own turn, so a reply the router writes first is thrown away after the time it took; got %d words call(s)", len(languageModel.requests))
	}
	if decision.Route != agentcontract.TurnRouteAnswerQuestion || decision.UserFacingReply != "" {
		t.Fatalf("expected the decision to hand the answer to the agent, got %+v", decision)
	}
}

func TestAnAnswerThatNeedsWorkStatesOnlyWhatItExpects(t *testing.T) {
	languageModel := &sequenceLanguageModel{contents: []string{`{"expectedResults":[]}`}}
	outcome := clarifyOutcome()
	outcome.TurnDecision.Route = agentcontract.TurnRouteAnswerQuestion
	outcome.TurnDecision.Classification = agentcontract.IntakeClassificationBoundedTask
	outcome.TurnDecision.TaskShape = agentcontract.TaskShapeMaintenanceTask
	turnRouter := turnRouterWith(languageModel, outcome)

	if _, errorValue := turnRouter.Plan(context.Background(), agentcontract.AgentRequest{Prompt: "이번 주 일정 알려줘", ResponseLanguage: "ko"}); errorValue != nil {
		t.Fatal(errorValue)
	}
	if len(languageModel.requests) != 1 || strings.Contains(languageModel.requests[0].StructuredOutputSchema.Document, "userFacingReply") {
		t.Fatalf("an answer that needs tools is worked on by the agent, which writes the reply; the router states only the expected results, got %+v", languageModel.requests)
	}
}
