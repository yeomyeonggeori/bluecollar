package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const askForTheWorkbook = "거래처 목록을 엑셀로 만들어줘"

func workbookMade() []turnObservation {
	return fileMadeByCommandThenDelivered("python3 make_list.py ~/documents/clients.xlsx", "clients.xlsx", "application/vnd.ms-excel")
}

func unmetWorkbookCheck(t *testing.T, observations []turnObservation, gap string) (changeCheck, *scriptedDecisionModel) {
	t.Helper()
	decisionModel := &scriptedDecisionModel{noul: map[string]float64{"expected0": 0.1}, choice: map[string]string{"gap0": gap}}
	request := AgentTurnRequest{Prompt: askForTheWorkbook, ToolSet: kernelFileToolSet()}
	check, errorValue := checkExpectedChanges(context.Background(), decisionModel, request, []string{askForTheWorkbook}, observations)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return check, decisionModel
}

func TestTheChangeCheckIsToldWhetherAnyFileWasDelivered(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		observations []turnObservation
		wantedState  string
		isTold       bool
	}{
		{name: "left in the workspace", observations: workbookMade()[:1], wantedState: `"isAnyFileDelivered":false`, isTold: true},
		{name: "delivered", observations: workbookMade(), wantedState: `"isAnyFileDelivered":true`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, decisionModel := unmetWorkbookCheck(t, testCase.observations, changeGapWorkLeft)

			state, _ := json.Marshal(decisionModel.requests[0].State)
			asked, _ := json.Marshal(decisionModel.requests[0].Questions)
			gaps, _ := json.Marshal(decisionModel.requests[1].Questions)
			if !strings.Contains(string(state), testCase.wantedState) || strings.Contains(string(asked), "no file has reached the user") != testCase.isTold {
				t.Fatalf("expected %s and told=%v, got %s %s", testCase.wantedState, testCase.isTold, state, asked)
			}
			if strings.Contains(string(gaps), changeGapFileDelivery) != testCase.isTold {
				t.Fatalf("expected delivery offered as what is missing only when nothing was delivered, got %s", gaps)
			}
		})
	}
}

func TestWorkWaitingOnlyForDeliveryIsToldHowAFileReachesThePerson(t *testing.T) {
	check, _ := unmetWorkbookCheck(t, workbookMade()[:1], changeGapFileDelivery)

	if message := unmetChangesMessage(check); !strings.Contains(message, "path in its attachments") || strings.Contains(message, "what was done does not carry it out") {
		t.Fatalf("expected the work told to attach the file it made, got %q", message)
	}
}

func TestAReplyWhoseFileWasNeverDeliveredSaysSo(t *testing.T) {
	check, _ := unmetWorkbookCheck(t, workbookMade()[:1], changeGapFileDelivery)
	rewrite := finishReplyRewrite{unmet: changesOnlyWorkCanFinish(check), awaiting: check.AwaitsRequester, undelivered: check.AwaitsDelivery}

	prompt := buildFinishReplyRewritePrompt(AgentTurnRequest{Prompt: askForTheWorkbook}, "거래처 목록을 첨부했습니다.", rewrite)

	if len(rewrite.unmet) != 0 || !rewrite.isNeeded() || !strings.Contains(prompt, "the file is not attached") {
		t.Fatalf("expected the reply told to say the file is not attached, got %q", prompt)
	}
}
