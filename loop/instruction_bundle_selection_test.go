package loop

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func skillsUsing(toolName string, skillNames ...string) []SkillInstruction {
	skillInstructions := []SkillInstruction{}
	for _, skillName := range skillNames {
		skillInstructions = append(skillInstructions, SkillInstruction{
			Name:           skillName,
			Description:    "Guides " + skillName + ".",
			Prompt:         "BODY OF " + skillName,
			ToolReferences: []string{toolName},
			Source:         InstructionSource{Path: "skills/" + skillName + "/SKILL.md", SkillName: skillName},
		})
	}
	return skillInstructions
}

func TestOnlyTheJudgedSkillsAreRead(t *testing.T) {
	bundle := instructionBundleWithJudgedSkills(InstructionBundle{Prompt: "base", Skills: skillsUsing("bash", "office", "mail")}, AgentRequest{ToolSet: testToolSet([]string{"bash"})}, []string{"office"})

	if !strings.Contains(bundle.SkillPrompt, "BODY OF office") || strings.Contains(bundle.SkillPrompt, "BODY OF mail") {
		t.Fatalf("expected the judged skill's body and no other, got %q", bundle.SkillPrompt)
	}
	if names := selectedSkillNameList(bundle.SkillDecisions); strings.Join(names, ",") != "office" {
		t.Fatalf("expected only the judged skill recorded as read, got %v", names)
	}
}

func TestEveryJudgedSkillIsReadHoweverManyThereAre(t *testing.T) {
	skillNames := []string{}
	for index := range 12 {
		skillNames = append(skillNames, fmt.Sprintf("skill-%02d", index))
	}

	bundle := instructionBundleWithJudgedSkills(InstructionBundle{Skills: skillsUsing("bash", skillNames...)}, AgentRequest{ToolSet: testToolSet([]string{"bash"})}, skillNames)

	for _, skillName := range skillNames {
		if !strings.Contains(bundle.SkillPrompt, "BODY OF "+skillName) {
			t.Fatalf("a count must not drop %s, which the decision model judged the turn needs", skillName)
		}
	}
}

func TestAJudgedSkillWhoseToolsNobodyCanReachIsNotRead(t *testing.T) {
	bundle := instructionBundleWithJudgedSkills(InstructionBundle{Skills: skillsUsing("message_send", "messages")}, AgentRequest{ToolSet: testToolSet([]string{"bash"})}, []string{"messages"})

	if strings.Contains(bundle.SkillPrompt, "BODY OF messages") {
		t.Fatal("a skill none of whose tools can be called only misleads")
	}
	if len(bundle.SkillDecisions) != 1 || bundle.SkillDecisions[0].Reason != "missing_tool_references" || len(bundle.SkillDecisions[0].MissingToolReferences) != 1 {
		t.Fatalf("expected the reason it was left out on the record, got %+v", bundle.SkillDecisions)
	}
}

func TestInstructionBundleWithToolOwningSkillsSelectsMissedOwner(t *testing.T) {
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{Name: "web-search", ToolReferences: []string{"web_search"}},
			{Name: "direct-message", ToolReferences: []string{"message_send", "message_send"}},
		},
		SkillDecisions: []SkillSelectionDecision{{Name: "web-search", Status: "selected", Reason: judgedSkillReason}},
	}

	amendedBundle := instructionBundleWithToolOwningSkills(instructionBundle, AgentRequest{}, []string{"message_send", "edit"})

	if !selectedSkillNames(amendedBundle.SkillDecisions)["direct-message"] {
		t.Fatalf("expected the skill owning a suggested tool to be selected, got %+v", amendedBundle.SkillDecisions)
	}
	unchangedBundle := instructionBundleWithToolOwningSkills(instructionBundle, AgentRequest{}, []string{"web_search"})
	if selectedSkillNames(unchangedBundle.SkillDecisions)["direct-message"] {
		t.Fatalf("expected no owner selection without a suggested tool match, got %+v", unchangedBundle.SkillDecisions)
	}
}

func TestSkillsWithNothingToSayCarryNoGuidance(t *testing.T) {
	prompt := buildSelectedSkillInstructionPrompt([]SkillInstruction{{Name: "presentation"}, {Name: "paperwork"}})

	if prompt != "" {
		t.Fatalf("three paragraphs about how to use skills, and no skills: %q", prompt)
	}
}

func TestASkillWithSomethingToSayCarriesTheGuidance(t *testing.T) {
	prompt := buildSelectedSkillInstructionPrompt([]SkillInstruction{{Name: "presentation"}, {Name: "paperwork", Prompt: "fill the form"}})

	if !strings.Contains(prompt, "Available skill references:") || !strings.Contains(prompt, "fill the form") {
		t.Fatalf("the skill that has something to say still brings its guidance: %q", prompt)
	}
	if strings.Contains(prompt, "Skill: presentation") {
		t.Fatalf("a skill with an empty prompt has nothing to contribute: %q", prompt)
	}
}

func TestASkillBodyRidesOnlyWithItsTools(t *testing.T) {
	shellOnly := toolcontract.NewToolSet([]string{toolcontract.BashToolName})
	memorySkill := SkillInstruction{Name: "memory", Prompt: "Call memory_search before answering.", ToolReferences: []string{"memory_search", "memory_remember"}}
	workflowSkill := SkillInstruction{Name: "handbook", Prompt: "Follow the escalation order."}

	kept := skillInstructionsWhoseToolsAreCallable(shellOnly, []SkillInstruction{memorySkill, workflowSkill})

	if len(kept) != 1 || kept[0].Name != "handbook" {
		t.Fatalf("a body ordering calls to tools the palette does not hold rides on every request as weight the model cannot act on: %+v", kept)
	}
}

func TestToolSetForAgentTurnExposesSelectedSkillToolsAlongsideKernel(t *testing.T) {
	fullToolSet := testToolSet([]string{
		"conversation_history",
		"memory_search",
		"bash",
		"task_add",
		"task_list",
		"schedule_create",
	})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{
				Name:           "task-manager",
				ToolReferences: []string{"bash", "task_add", "task_list"},
			},
			{
				Name:           "scheduled-task",
				ToolReferences: []string{"schedule_create"},
			},
		},
		SkillDecisions: []SkillSelectionDecision{{Name: "task-manager", Status: "selected"}},
	}

	filteredToolSet := toolSetForAgentTurn(fullToolSet, instructionBundle, AgentRequest{Prompt: "업무 만들어줘"}, ExecutionPlan{}, false, OutcomeContract{})

	for _, toolName := range []string{"bash", "conversation_history"} {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected kernel tool %s to remain available, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
	for _, toolName := range []string{"memory_search", "schedule_create"} {
		if filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected unselected tool %s to stay hidden, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
	for _, toolName := range []string{"task_add", "task_list"} {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected selected skill tool %s to be directly callable, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
}

func TestSelectedFlowSkillExposesRegisteredDirectToolsFromKernelPalette(t *testing.T) {
	toolSet := toolcontract.NewToolSet(testBuiltInToolNames())
	for _, toolName := range append(testBuiltInToolNames(), "task_add", "task_list", "task_update", "task_delete") {
		registerTestTool(toolSet, toolcontract.ToolDefinition{Name: toolName}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return testToolSuccess("ok"), nil
		})
	}
	flowSkill := SkillInstruction{
		Name:           "internkim-flow",
		ToolReferences: []string{"task_add", "task_list", "task_update", "task_delete"},
	}
	request := AgentRequest{ToolSet: toolSet}

	if !flowSkill.IsReachableWith(toolSet) {
		t.Fatal("expected registered direct tools to make internkim-flow reachable")
	}

	instructionBundle := InstructionBundle{
		Skills:         []SkillInstruction{flowSkill},
		SkillDecisions: []SkillSelectionDecision{{Name: flowSkill.Name, Status: "selected"}},
	}
	filteredToolSet := toolSetForAgentTurn(toolSet, instructionBundle, request, ExecutionPlan{}, false, OutcomeContract{})
	for _, toolName := range flowSkill.ToolReferences {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected selected flow tool %s to be directly exposed, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
}

func TestToolSetForAgentTurnExposesOnlyPinnedNonKernelTools(t *testing.T) {
	fullToolSet := testToolSet([]string{
		"conversation_history",
		"memory_search",
		"schedule_list",
		"bash",
		"write",
		"schedule_create",
		"mail_message_search",
	})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{
			{Name: "scheduled-task", ToolReferences: []string{"schedule_create"}},
			{Name: "mail", ToolReferences: []string{"mail_message_search"}},
		},
		SkillDecisions: []SkillSelectionDecision{{Name: "scheduled-task", Status: "selected"}},
	}

	filteredToolSet := toolSetForAgentTurn(fullToolSet, instructionBundle, AgentRequest{
		Prompt:          "내일 알려줘",
		PinnedToolNames: []string{"schedule_create"},
	}, ExecutionPlan{}, false, OutcomeContract{})

	for _, toolName := range []string{"bash", "write", "schedule_create", "conversation_history"} {
		if !filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected tool %s to remain available, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
	for _, toolName := range []string{"memory_search", "schedule_list", "mail_message_search"} {
		if filteredToolSet.IsAllowed(toolName) {
			t.Fatalf("expected unpinned non-kernel tool %s to be hidden, got %+v", toolName, filteredToolSet.ListToolNames())
		}
	}
}

func TestToolSetForAgentTurnHidesSendToolButKeepsKernelToolForNonSendOutcome(t *testing.T) {
	fullToolSet := testToolSet([]string{"message_send", "write"})
	instructionBundle := InstructionBundle{
		Skills: []SkillInstruction{{
			Name:           "direct-message",
			ToolReferences: []string{"message_send"},
		}},
		SkillDecisions: []SkillSelectionDecision{{Name: "direct-message", Status: "selected"}},
	}
	filteredToolSet := toolSetForAgentTurn(fullToolSet, instructionBundle, AgentRequest{Prompt: "사업계획서 작성해줘"}, ExecutionPlan{}, false, OutcomeContract{})

	if !filteredToolSet.IsAllowed("message_send") {
		t.Fatalf("expected selected send tool to be directly callable, got %+v", filteredToolSet.ListToolNames())
	}
	if !filteredToolSet.IsAllowed("write") {
		t.Fatalf("expected kernel tool write to remain available, got %+v", filteredToolSet.ListToolNames())
	}
}

func TestAgentKernelActionSchemaExposesTypedInitialTools(t *testing.T) {
	intakeLanguageModel := &sequenceLanguageModel{contents: []string{
		`{"route":"start_task","classification":"bounded_task","taskShape":"maintenance_task","level":"low","requestedOutputFormats":null,"initialToolNames":["schedule_create"],"reason":"schedule request","userFacingReply":""}`,
	}}
	replyLanguageModel := &sequenceLanguageModel{contents: []string{
		finishMessageDocument("done"),
	}}
	services := newKernelIntakeTestServices(replyLanguageModel, intakeLanguageModel)
	services.kernel.UseInstructionBundleLoader(func() InstructionBundle {
		return InstructionBundle{Skills: []SkillInstruction{
			{
				Name:           "scheduled-task",
				Description:    "Create schedule, scheduled, reminder, repeat, and repeated tasks.",
				WhenToUse:      "Use for reminders, scheduled tasks, repeat requests, 1분에 한 번씩, and 10번 repeated work.",
				Prompt:         "Use schedule_create for reminders.",
				TriggerHints:   []string{"schedule", "reminder", "repeat", "10번"},
				ToolReferences: []string{"schedule_create"},
				Source:         InstructionSource{Path: "skills/scheduled-task/SKILL.md", SkillName: "scheduled-task"},
			},
			{
				Name:           "mail",
				Description:    "Search mail.",
				Prompt:         "Use mail.message.search.",
				ToolReferences: []string{"mail_message_search"},
				Source:         InstructionSource{Path: "skills/mail/SKILL.md", SkillName: "mail"},
			},
		}}
	})
	toolRegistry := newTestCapabilityToolSet([]string{"schedule_create", "mail_message_search", "schedule_list"})
	registerTestTool(toolRegistry, toolcontract.ToolDefinition{Name: toolcontract.AskInputToolName}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return toolcontract.ToolResult{}, nil
	})

	_, errorValue := runRoutedRequest(t, context.Background(), services.kernel, AgentRequest{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "person-1",
		},
		ConversationID: "conversation-1",
		Prompt:         "repeat this 10번",
		ToolSet:        toolRegistry,
	})
	if errorValue != nil {
		t.Fatalf("expected turn to complete: %v", errorValue)
	}
	if len(replyLanguageModel.requests) == 0 {
		t.Fatal("expected action request")
	}
	actionSchema := replyLanguageModel.requests[0].StructuredOutputSchema.Document
	offeredText := actionSchema
	for _, message := range replyLanguageModel.requests[0].Messages {
		offeredText += "\n" + message.Content
	}
	if !strings.Contains(offeredText, "\n- schedule_create: ") {
		t.Fatalf("expected the initial schedule_create to be offered, got %s", offeredText)
	}
	if strings.Contains(actionSchema, toolcontract.AskInputToolName) {
		t.Fatalf("expected ask_input to stay hidden without a typed interaction requirement, got %s", actionSchema)
	}
	for _, domainToolName := range []string{"mail_message_search", "schedule_list"} {
		if strings.Contains(actionSchema, `"toolName":{"enum":["`+domainToolName+`"`) {
			t.Fatalf("expected unselected tool %s not to be directly callable, got %s", domainToolName, actionSchema)
		}
	}
}

func testToolSet(toolNames []string) *toolcontract.ToolSet {
	toolRegistry := newTestToolSet(toolNames)
	for _, toolName := range toolNames {
		registerTestTool(toolRegistry, testToolDescriptor(toolName), func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return toolcontract.ToolResult{}, nil
		})
	}
	return toolRegistry
}
