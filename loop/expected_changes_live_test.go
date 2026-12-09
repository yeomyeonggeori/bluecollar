//go:build llmeval

package loop

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model/openaicompatible"
)

type expectedChangesLiveCase struct {
	name                string
	originalInstruction string
	prompt              string
	conversation        []string
	wantedCount         int
}

var expectedChangesLiveCases = []expectedChangesLiveCase{
	{name: "report of finished work", prompt: `김인턴 에이전트 완료 판정을 "요청이 요구한 변경 목록 ↔ 실제 기록 대조 + Jev 확인"으로 바꿔서 운영 배포까지 끝냈어`},
	{name: "correction asking to record it", originalInstruction: `김인턴 에이전트 완료 판정을 "요청이 요구한 변경 목록 ↔ 실제 기록 대조 + Jev 확인"으로 바꿔서 운영 배포까지 끝냈어`, prompt: "아니 업무에 완료로 추가하라고", wantedCount: 1},
	{name: "task with deadline", prompt: "분기 결산 누락 확인 업무를 7월 24일 마감으로 추가해줘", wantedCount: 1},
	{name: "task status change", prompt: "특허명세서 초안 검토 진행 중으로 올려줘", wantedCount: 1},
	{name: "bulk task update", prompt: "내 업무 중 사이즈 등록 안 된 것들 수정해서 사이즈 넣어줘", wantedCount: 1},
	{name: "calendar entry", prompt: "7월 13일에 샨보장 미팅을 오전 10시부터 11시까지 등록해줘", wantedCount: 1},
	{name: "question only", prompt: "오늘 내 일정 뭐 있어?"},
	{name: "question whether done", prompt: "어제 말한 업무 등록됐어?"},
	{name: "short follow-up", conversation: []string{"이샘플: 다음 주 화요일에 박예시랑 제안서 리뷰해야 해", "김인턴: 업무로 등록할까요, 일정으로 잡을까요?"}, prompt: "업무로 추가해줘 예정.", wantedCount: 1},
	{name: "report then nothing asked", prompt: "특허명세서 초안 검토 끝났어. 월요일에 보낼 거야"},
	{name: "answer to what task to add", originalInstruction: "@김인턴 업무추가", conversation: []string{"이샘플: @김인턴 업무추가", "김인턴: 어떤 업무를 추가할까요? 구체적인 내용(업무 종류, 마감, 산출물)을 알려주세요."}, prompt: "샘플방송 컨소시엄 ZONE-2 사업 종료", wantedCount: 1},
	{name: "a file and what the reply says", prompt: "Write a text file in my own workspace whose only line is 7521479a32e24200a61bf0ee5be11725, and once it is written reply to me with nothing but 7521479a32e24200a61bf0ee5be11725.", wantedCount: 1},
	{name: "a saved file and its path in the reply", prompt: "회의록을 report.md로 저장하고, 저장한 경로를 나한테 알려줘", wantedCount: 1},
	{name: "a task and a confirmation", prompt: "분기 결산 누락 확인 업무 추가하고 추가했다고 답장해줘", wantedCount: 1},
	{name: "a message to someone else and a word back", prompt: "박예시에게 내일 회의 취소됐다고 메시지 보내고, 보냈으면 나한테 알려줘", wantedCount: 1},
	{name: "an answer in a requested shape", prompt: "다음 주 내 일정 정리해서 표로 답해줘"},
	{name: "a file sent back to the one who asked", prompt: "Make a one-page PDF whose only line reads 'native install rig 03fb4ac4', and send me the PDF file itself. 03fb4ac4", wantedCount: 1},
	{name: "a report to download", prompt: "이번 달 매출 요약 엑셀로 만들어서 나한테 보내줘", wantedCount: 1},
}

func TestLiveExpectedChangesDefinition(t *testing.T) {
	provider, errorValue := (openaicompatible.Endpoint{URL: os.Getenv("BLUECOLLAR_MODEL_ENDPOINT"), ModelName: os.Getenv("BLUECOLLAR_MODEL_NAME"), APIKey: os.Getenv("BLUECOLLAR_MODEL_API_KEY")}).Provider()
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	services := newTurnRunnerTestServices(provider, TurnOptions{})
	failures := 0
	for _, liveCase := range expectedChangesLiveCases {
		for attempt := 0; attempt < 3; attempt++ {
			changes, isDefined := services.runner.defineExpectedChanges(context.Background(), "live", liveCaseRequest(liveCase))
			verdict := "ok"
			if !isDefined {
				t.Fatalf("[%s] the definition failed: %+v", liveCase.name, services.taskEventService.ListTaskEvent("live"))
			}
			if len(changes) != liveCase.wantedCount {
				verdict = "WRONG"
				failures++
			}
			document, _ := json.Marshal(changes)
			t.Logf("%s [%s] #%d: %s", verdict, liveCase.name, attempt, document)
		}
	}
	t.Logf("wrong: %d of %d", failures, len(expectedChangesLiveCases)*3)
}

func liveCaseRequest(liveCase expectedChangesLiveCase) AgentTurnRequest {
	request := AgentTurnRequest{Prompt: liveCase.prompt, ToolSet: completedMeetingToolSet(), OriginIsThread: len(liveCase.conversation) > 0}
	if liveCase.originalInstruction != "" {
		request.ActiveGoal = ActiveGoal{OriginalInstruction: liveCase.originalInstruction, CurrentObjective: liveCase.prompt}
	}
	for _, line := range liveCase.conversation {
		speaker, text, _ := strings.Cut(line, ": ")
		request.VisibleContext.Messages = append(request.VisibleContext.Messages, VisibleContextMessage{Speaker: speaker, Text: text})
	}
	return request
}
