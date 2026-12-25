package loop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const askForTheWorkbook = "거래처 목록을 엑셀로 만들어줘"

func TestTheChangeCheckIsToldThatAFileMadeByACommandWasNeverDelivered(t *testing.T) {
	made := fileMadeByCommandThenDelivered("python3 make_list.py ~/documents/clients.xlsx", "clients.xlsx", "application/vnd.ms-excel")
	request := AgentTurnRequest{Prompt: askForTheWorkbook, ToolSet: kernelFileToolSet()}
	for _, testCase := range []struct {
		name         string
		observations []turnObservation
		wantedState  string
		isTold       bool
	}{
		{name: "left in the workspace", observations: made[:1], wantedState: `"isAnyFileDelivered":false`, isTold: true},
		{name: "delivered", observations: made, wantedState: `"isAnyFileDelivered":true`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			decisionModel := &scriptedDecisionModel{noul: map[string]float64{"expected0": 0.1}, choice: map[string]string{"gap0": changeGapWorkLeft}}

			check, errorValue := checkExpectedChanges(context.Background(), decisionModel, request, []string{askForTheWorkbook}, testCase.observations)

			if errorValue != nil {
				t.Fatal(errorValue)
			}
			state, _ := json.Marshal(decisionModel.requests[0].State)
			questions, _ := json.Marshal(decisionModel.requests[0].Questions)
			if !strings.Contains(string(state), testCase.wantedState) || strings.Contains(string(questions), "no file has reached the user") != testCase.isTold {
				t.Fatalf("expected %s and told=%v, got %s %s", testCase.wantedState, testCase.isTold, state, questions)
			}
			if strings.Contains(unmetChangesMessage(check), "No file has been delivered") != testCase.isTold {
				t.Fatalf("expected the work told only when nothing was delivered, got %q", unmetChangesMessage(check))
			}
		})
	}
}
