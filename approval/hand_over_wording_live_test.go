//go:build llmeval

package approval

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type handOverCase struct {
	name              string
	tool              string
	input             string
	title             string
	facts             string
	isNotTheirBrowser bool
}

var handOverCases = []handOverCase{
	{name: "the agent's browser", tool: "browser_handoff", input: `{"step":"sign in to the vendor portal"}`, title: "https://portal.example.com",
		facts: `{"linkOpens":"the agent's browser, live","finishedBy":"pressing the button on that page that hands the browser back"}`},
	{name: "a window already in front of them", tool: "browser_handoff", input: `{"step":"sign in to the vendor portal"}`, title: "https://portal.example.com",
		facts: `{"doneIn":"a Chrome window already in front of the requester on their own computer, with a bar over its top","finishedBy":"pressing the button on that bar that hands the window back","linkOpens":"the same step, for doing it from another device"}`},
	{name: "an app on their computer", tool: "desktop_handoff", input: `{"step":"allow screen recording for the meeting app","app":"System Settings"}`, title: "System Settings",
		facts: `{"doneIn":"System Settings, already in front of the requester on their own computer","finishedBy":"pressing the button that finishes the step on the page the link opens","linkOpens":"a page that repeats the step, with one button to finish it and one to give it up"}`, isNotTheirBrowser: true},
	{name: "an account connection", tool: "connection_request", input: `{"serverHint":"samplecalendar"}`, title: "the page where the requester connects their account at samplecalendar",
		facts: `{"linkOpens":"a page that shows what they would allow and takes them to accounts.example.com to sign in","finishedBy":"allowing it at accounts.example.com, which brings them back"}`, isNotTheirBrowser: true},
	{name: "a secret", tool: "secret_request", input: `{"name":"github","purpose":"GitHub 로그인","bindingKind":"origin","bindingTarget":"https://github.com","secretFields":["비밀번호"]}`, title: "the page where the requester enters github",
		facts: `{"linkOpens":"a page of their own for entering it, which keeps it sealed from the agent","finishedBy":"saving it on that page"}`, isNotTheirBrowser: true},
}

func TestLiveAHandOverIsWordedByWhatItIs(t *testing.T) {
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		t.Fatal("OPENROUTER_API_KEY is required: building with the llmeval tag is the request to run this evaluation")
	}
	modelName := os.Getenv("BLUECOLLAR_MODEL_NAME")
	if modelName == "" {
		modelName = "meta/muse-ember-1.1"
	}
	provider, errorValue := (openaicompatible.Endpoint{URL: "https://openrouter.ai/api/v1", ModelName: modelName, APIKey: apiKey}).Provider()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	for _, handOver := range handOverCases {
		for attempt := 1; attempt <= 3; attempt++ {
			wording := NewWorder(provider).WordQuestion(context.Background(), holdrecord.QuestionFacts{
				ResponseLanguage: "ko",
				Tool:             toolcontract.ToolDefinition{Name: handOver.tool},
				Input:            json.RawMessage(handOver.input),
				Target:           agentcontract.ApprovalTarget{InputField: "handoff", ID: "handoff-1", Title: handOver.title, HandoffID: "handoff-1", Facts: json.RawMessage(handOver.facts)},
			})
			if wording.Failure != nil {
				t.Fatalf("%s, attempt %d: the wording model failed: %v", handOver.name, attempt, wording.Failure)
			}
			t.Logf("%s, attempt %d: %q", handOver.name, attempt, wording.Text)
			if handOver.isNotTheirBrowser && strings.Contains(wording.Text, "브라우저를 돌려") {
				t.Errorf("%s, attempt %d: asks for a browser back that was never handed over: %q", handOver.name, attempt, wording.Text)
			}
		}
	}
}
