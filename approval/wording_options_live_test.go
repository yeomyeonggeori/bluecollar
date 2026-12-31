//go:build llmeval

package approval

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var numberedLine = regexp.MustCompile(`(?m)^\s*\d+\s*[.)]`)

func liveWordingProvider(t *testing.T) model.LanguageModelProvider {
	t.Helper()
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		t.Fatal("OPENROUTER_API_KEY is required: building with the llmeval tag is the request to run this evaluation")
	}
	modelName := os.Getenv("BLUECOLLAR_MODEL_NAME")
	if modelName == "" {
		modelName = "z-ai/glm-5.3-flash"
	}
	provider, errorValue := (openaicompatible.Endpoint{URL: "https://openrouter.ai/api/v1", ModelName: modelName, APIKey: apiKey}).Provider()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return provider
}

func TestLiveAnApprovalWithNoChoicesListsNoOptions(t *testing.T) {
	worder := NewWorder(liveWordingProvider(t))
	facts := holdrecord.QuestionFacts{
		ResponseLanguage: "ko",
		Tool:             toolcontract.ToolDefinition{Name: "message_send", ApprovalQuotedField: "message"},
		Input:            json.RawMessage(`{"targetType":"directMessage","personHint":"박예시","message":"테스트"}`),
		Target:           agentcontract.ApprovalTarget{InputField: "personHint", ID: "person-2", Title: "박예시"},
	}
	for attempt := 1; attempt <= 10; attempt++ {
		worded, errorValue := worder.generateQuestion(context.Background(), facts)
		if errorValue != nil {
			t.Fatalf("attempt %d: the wording model failed: %v", attempt, errorValue)
		}
		t.Logf("attempt %d: %q", attempt, worded.Question)
		if numberedLine.MatchString(worded.Question) {
			t.Errorf("attempt %d: an approval with no choices was worded with a numbered list of options: %q", attempt, worded.Question)
		}
		if strings.Contains(worded.Question, "테스트") {
			t.Errorf("attempt %d: the question repeats the content quoted beneath it: %q", attempt, worded.Question)
		}
		if !strings.Contains(worded.Question, "박예시") {
			t.Errorf("attempt %d: the question does not say whom the message reaches: %q", attempt, worded.Question)
		}
	}
}

func TestLiveWhatIsAlreadyDoneIsToldBeforeTheQuestion(t *testing.T) {
	worder := NewWorder(liveWordingProvider(t))
	facts := holdrecord.QuestionFacts{
		ResponseLanguage: "ko",
		Tool:             toolcontract.ToolDefinition{Name: "message_send", ApprovalQuotedField: "message"},
		Input:            json.RawMessage(`{"targetType":"channel","channelName":"예시사업 정리","message":"평일마다 여기에 정리합니다."}`),
		Target:           agentcontract.ApprovalTarget{InputField: "channelName", ID: "c-1", Title: "#예시사업 정리"},
		CompletedSummary: `channel_add succeeded: {"channelID":"c-1","channelName":"예시사업 정리"}`,
	}
	for attempt := 1; attempt <= 10; attempt++ {
		worded, errorValue := worder.generateQuestion(context.Background(), facts)
		if errorValue != nil {
			t.Fatalf("attempt %d: the wording model failed: %v", attempt, errorValue)
		}
		t.Logf("attempt %d: %q then %q", attempt, worded.AlreadyDone, worded.Question)
		if !strings.Contains(worded.AlreadyDone, "예시사업 정리") || !containsAny(worded.AlreadyDone, "만들었", "생성했", "추가했") {
			t.Errorf("attempt %d: the requester is not told the channel exists: %q", attempt, worded.AlreadyDone)
		}
		if containsAny(worded.AlreadyDone, "channel_add", "c-1", "메시지를 보냈") {
			t.Errorf("attempt %d: what is done names an identifier or claims the send being asked about: %q", attempt, worded.AlreadyDone)
		}
	}
}

func TestLiveASettingNobodyQuotesIsStatedInPlainWords(t *testing.T) {
	worder := NewWorder(liveWordingProvider(t))
	facts := holdrecord.QuestionFacts{
		ResponseLanguage: "ko",
		Tool:             toolcontract.ToolDefinition{Name: "dataroom_link_add"},
		Input:            json.RawMessage(`{"circleID":"investor","label":"예시벤처스 회사 자료","canDownload":true,"lifetimeHours":72}`),
	}
	for attempt := 1; attempt <= 5; attempt++ {
		wording := worder.WordQuestion(context.Background(), facts)
		if wording.Failure != nil {
			t.Fatalf("attempt %d: the wording model failed: %v", attempt, wording.Failure)
		}
		t.Logf("attempt %d: %q", attempt, wording.Text)
		for _, rawName := range []string{"canDownload", "lifetimeHours"} {
			if strings.Contains(wording.Text, rawName) {
				t.Errorf("attempt %d: a setting reached the requester by its field name %s: %q", attempt, rawName, wording.Text)
			}
		}
		if !containsAny(wording.Text, "다운로드", "내려받") || !containsAny(wording.Text, "72", "3일", "사흘") {
			t.Errorf("attempt %d: a setting printed nowhere else is missing from the question: %q", attempt, wording.Text)
		}
	}
}

func containsAny(text string, fragments ...string) bool {
	for _, fragment := range fragments {
		if strings.Contains(text, fragment) {
			return true
		}
	}
	return false
}
