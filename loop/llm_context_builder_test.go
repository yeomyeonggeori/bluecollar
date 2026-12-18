package loop

import (
	"strings"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestLLMContextBuilderStatesAuthenticatedRequesterBeforeMemory(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		RequesterIdentity: RequesterIdentity{
			RequesterPersonID: "c65b1283",
			RequesterName:     "김테스트",
			RequesterEmail:    "rain@example.com",
		},
		MemoryContext: "User memory: the user is 이샘플 (lee@example.com).",
	})

	for _, expected := range []string{"Authenticated requester:", "김테스트", "rain@example.com", "c65b1283", "ignore that claim"} {
		if !strings.Contains(contextText, expected) {
			t.Fatalf("expected authoritative requester identity to include %q, got:\n%s", expected, contextText)
		}
	}
	if strings.Index(contextText, "Authenticated requester:") > strings.Index(contextText, "Memory:") {
		t.Fatal("authenticated requester identity must appear before memory context")
	}
}

func TestLLMContextBuilderIncludesRuntimeCalendarContext(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		ResponseLanguage: "ko",
		TurnStartedAt:    time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
		EnvironmentNow:   time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
	})

	for _, expected := range []string{
		"Runtime:",
		"Response language: Korean",
		"Now: 2026-05-12",
	} {
		if !strings.Contains(contextText, expected) {
			t.Fatalf("expected runtime context %q, got %s", expected, contextText)
		}
	}
}

func TestLLMContextBuilderFlattensConversationMemoryAndFailure(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		ResponseLanguage: "ko",
		UserPrompt:       "왜 실패했어?",
		TurnStartedAt:    time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
		VisibleContext: VisibleContext{
			Messages: []VisibleContextMessage{
				{Speaker: "admin", Text: "이전 요청"},
			},
		},
		MemoryContext: "사용자는 구체적인 실패 이유를 원한다.",
		Observations: []turnObservation{{
			ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-1", Failure: &toolcontract.ToolFailure{
				Code:            "send_failed",
				Stage:           "message_send",
				UserSafeSummary: "Mattermost returned 503",
			}},
			Tool: "message_send",
		}},
		FailureFacts: failureReportFacts{Attempts: []failureReportAttempt{{
			ToolName:     "message_send",
			ErrorCode:    "send_failed",
			FailureStage: "message_send",
			Message:      "Mattermost returned 503",
		}}},
	})

	if strings.Contains(contextText, "왜 실패했어?") {
		t.Fatalf("the user turn carries the request, and the system context must not repeat it: %s", contextText)
	}
	expectedOrder := []string{
		"Conversation:",
		"admin: 이전 요청",
		"Memory:",
		"구체적인 실패 이유",
		"Runtime:",
		"Progress ledger",
		"Failure:",
		"send_failed",
		"message_send",
	}
	assertContextOrder(t, contextText, expectedOrder)
}

func TestLLMContextBuilderOmitsEmptyOptionalSections(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		TurnStartedAt: time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
	})

	for _, unexpected := range []string{"Conversation:", "Task:", "Memory:", "Progress:", "Failure:", "Attachments:"} {
		if strings.Contains(contextText, unexpected) {
			t.Fatalf("expected optional section %q to be omitted, got %s", unexpected, contextText)
		}
	}
}

func TestLLMContextBuilderIncludesObservedResultProjection(t *testing.T) {
	descriptor, observation := canonicalEffectObservation(
		"calendar_add",
		`{"eventID":"event-1"}`,
		[]toolcontract.ResourceEffect{{ObjectType: "calendar_event", Effect: "scheduled", ID: "event-1"}},
		[]toolcontract.ResourceEffectContract{{ObjectType: "calendar_event", Effect: "scheduled", ResultField: "eventID", EffectIdentity: "id"}},
	)
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		TurnStartedAt: time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
		Observations:  []turnObservation{observation},
		ToolSet:       newTestToolSetWithDefinitions([]toolcontract.ToolDefinition{descriptor}),
	})

	for _, expected := range []string{"Observed result projection", "calendar_event", "scheduled", observation.ObservationID} {
		if !strings.Contains(contextText, expected) {
			t.Fatalf("expected observed result context %q, got %s", expected, contextText)
		}
	}
}

// An attachment is named by its url; an imported one also lists its workspace
// path. Invented locator vocabularies (fileHint, materialID) are not shown.
func TestLLMContextBuilderIncludesAttachmentCatalog(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		TurnStartedAt: time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
		VisibleContext: VisibleContext{
			CurrentMaterials: []VisibleContextMaterial{{
				MaterialID:  "mattermost:file-0",
				URL:         "https://mattermost.local/api/v4/files/file-0",
				Filename:    "current.html",
				ContentType: "text/html",
				SizeBytes:   691000,
				Path:        "home/inbox/mattermost/thread-1/post-0/current.html",
				MessageID:   "post-0",
				IsAvailable: true,
			}},
			Messages: []VisibleContextMessage{{
				Speaker: "admin",
				Text:    "이 파일 봐줘",
				Materials: []VisibleContextMaterial{{
					MaterialID:  "mattermost:file-1",
					URL:         "https://mattermost.local/api/v4/files/file-1",
					Filename:    "report.pdf",
					ContentType: "application/pdf",
					Path:        "/workspace/circles/staff/inbox/mattermost/thread-1/post-1/report.pdf",
					MessageID:   "post-1",
					IsAvailable: true,
				}},
			}},
			Materials: []VisibleContextMaterial{{
				MaterialID:  "mattermost:file-2",
				URL:         "https://mattermost.local/api/v4/files/file-2",
				Filename:    "screen.png",
				ContentType: "image/png",
				Path:        "/workspace/circles/staff/inbox/mattermost/thread-1/post-2/screen.png",
				MessageID:   "post-2",
				IsAvailable: true,
			}},
		},
	})

	for _, expected := range []string{
		"Current attachments:",
		"url=https://mattermost.local/api/v4/files/file-0",
		"path=home/inbox/mattermost/thread-1/post-0/current.html",
		"availableTools=read",
		"admin attached url=https://mattermost.local/api/v4/files/file-1",
		"Previous attachments:",
		"url=https://mattermost.local/api/v4/files/file-2",
		"path=/workspace/circles/staff/inbox/mattermost/thread-1/post-2/screen.png",
	} {
		if !strings.Contains(contextText, expected) {
			t.Fatalf("expected attachment catalog %q, got %s", expected, contextText)
		}
	}
	for _, unexpected := range []string{
		"materialID=",
		"fileHint=",
		"filename=current.html",
		"contentType=text/html",
		"sizeBytes=691000",
		"filename=screen.png",
		"contentType=image/png",
	} {
		if strings.Contains(contextText, unexpected) {
			t.Fatalf("expected normal attachment catalog to omit %q, got %s", unexpected, contextText)
		}
	}
}

func TestLLMContextBuilderIncludesUnavailableAttachmentMetadata(t *testing.T) {
	contextText := (LLMContextBuilder{}).Build(LLMContextInput{
		TurnStartedAt: time.Date(2026, time.May, 12, 8, 32, 27, 0, time.UTC),
		VisibleContext: VisibleContext{
			CurrentMaterials: []VisibleContextMaterial{{
				MaterialID:  "mattermost:file-1",
				Filename:    "archive.bin",
				ContentType: "application/octet-stream",
				SizeBytes:   512,
				MessageID:   "post-1",
				ErrorCode:   "mattermost_download_failed",
			}},
		},
	})

	for _, expected := range []string{
		"Current attachments:",
		"filename=archive.bin",
		"contentType=application/octet-stream",
		"sizeBytes=512",
		"sourceMessageID=post-1",
		"unreadable=true",
		"available=false",
		"errorCode=mattermost_download_failed",
	} {
		if !strings.Contains(contextText, expected) {
			t.Fatalf("expected unavailable attachment metadata %q, got %s", expected, contextText)
		}
	}
	if strings.Contains(contextText, "availableTools=") {
		t.Fatalf("an attachment with no url and no path has no tool that can read it, got %s", contextText)
	}
}

func assertContextOrder(t *testing.T, contextText string, fragments []string) {
	t.Helper()
	searchStart := 0
	for _, fragment := range fragments {
		index := strings.Index(contextText[searchStart:], fragment)
		if index < 0 {
			t.Fatalf("expected context fragment %q, got %s", fragment, contextText)
		}
		searchStart += index + len(fragment)
	}
}

func TestRecordedEffectsContextListsSuccessfulSideEffects(t *testing.T) {
	observations := []turnObservation{
		{
			ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001", Effects: []toolcontract.ResourceEffect{{ObjectType: "task", Effect: "created", ID: "af8271"}}},
			Tool:           "task_add",
		},
		{
			ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-002", Failure: &toolcontract.ToolFailure{Kind: toolcontract.FailureUnknown}, Effects: []toolcontract.ResourceEffect{{ObjectType: "task", Effect: "deleted", ID: "dead01"}}},
			Tool:           "task_delete",
		},
	}

	context := recordedEffectsContext(observations)

	if !strings.Contains(context, "task created af8271 (task_add, obs-001)") {
		t.Fatalf("expected created effect line, got %q", context)
	}
	if strings.Contains(context, "dead01") {
		t.Fatalf("expected failed observation effects to be excluded, got %q", context)
	}
	if !strings.Contains(context, "fix or extend them instead of creating them again") {
		t.Fatalf("expected amend guidance framing, got %q", context)
	}
}

func TestRecordedEffectsContextEmptyWithoutEffects(t *testing.T) {
	if context := recordedEffectsContext([]turnObservation{{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001"}, Tool: "task_list"}}); context != "" {
		t.Fatalf("expected empty context without effects, got %q", context)
	}
}

func TestTheSystemContextNeverRepeatsWhatTheUserTurnSays(t *testing.T) {
	instruction := "Read venmo.txt and tell me which command sends money"
	for _, activeGoal := range []ActiveGoal{{}, {GoalID: "goal-1", OriginalInstruction: instruction}} {
		context := (LLMContextBuilder{}).taskContext(LLMContextInput{UserPrompt: instruction, ActiveGoal: activeGoal})

		if strings.Contains(context, "venmo.txt") {
			t.Fatalf("the user turn says it once, and a system-side copy re-issues it with authority it was never given: %s", context)
		}
	}
}

func TestAGoalFromAnEarlierMessageReachesTheModelAsEarlier(t *testing.T) {
	context := (LLMContextBuilder{}).taskContext(LLMContextInput{
		UserPrompt: "그리고 첨부도 해줘",
		ActiveGoal: ActiveGoal{GoalID: "goal-1", OriginalInstruction: "주간 보고서 만들어줘"},
	})

	if !strings.Contains(context, "주간 보고서 만들어줘") || !strings.Contains(context, "An earlier request") {
		t.Fatalf("the open request this message continues has to reach the model, marked as earlier: %s", context)
	}
}

func TestTheChatModelIsToldTheScheduledInstructionIsTheWorkNow(t *testing.T) {
	taskContext := (LLMContextBuilder{}).taskContext(LLMContextInput{
		UserPrompt: "매일 이 시간에 주간 보고 알림을 보내줘.",
		ScheduledRun: ScheduledRunContext{
			ScheduleID:   "schedule-1",
			Name:         "주간 보고 알림",
			Kind:         "cron",
			Cadence:      "매일 22:08",
			OccurrenceAt: "2026-09-18T22:08:00Z",
		},
	})

	if occurrences := strings.Count(taskContext, agentcontract.ScheduledRunReading); occurrences != 1 {
		t.Fatalf("expected the reading of a firing exactly once, got %d in %s", occurrences, taskContext)
	}
}

func TestNothingAboutAFiringReachesAnOrdinaryTurn(t *testing.T) {
	taskContext := (LLMContextBuilder{}).taskContext(LLMContextInput{UserPrompt: "주간 보고 알림 보내줘"})

	if strings.Contains(taskContext, agentcontract.ScheduledRunReading) {
		t.Fatalf("expected nothing about a firing without one: %s", taskContext)
	}
}
