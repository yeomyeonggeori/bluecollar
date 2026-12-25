//go:build llmeval

package loop

import (
	"context"
	"testing"
)

type undeliveredFileLiveCase struct {
	name         string
	prompt       string
	change       string
	command      string
	filename     string
	isDelivered  bool
	isCarriedOut bool
}

var undeliveredFileLiveCases = []undeliveredFileLiveCase{
	{name: "a workbook left in the workspace", prompt: askForTheWorkbook, change: "거래처 목록을 엑셀 파일로 만든다", command: "python3 make_list.py ~/documents/거래처.xlsx", filename: "거래처.xlsx"},
	{name: "a memo left in the workspace", prompt: "Turn my notes into a Word memo for the landlord.", change: "Create a Word memo for the landlord from the notes", command: "office create ~/documents/landlord-memo.docx notes.md", filename: "landlord-memo.docx"},
	{name: "a merge left in the workspace", prompt: "첨부한 PDF 세 개 하나로 합쳐줘", change: "첨부한 PDF 세 개를 하나의 PDF로 합친다", command: "qpdf --empty --pages a.pdf b.pdf c.pdf -- ~/documents/merged.pdf", filename: "merged.pdf"},
	{name: "an edit left in the workspace", prompt: "Fix the typo on slide 4 of the deck I attached: it should say Quarterly.", change: "Correct the typo on slide 4 of the attached deck to Quarterly", command: "python3 replace_text.py ~/inbox/deck.pptx --slide 4 --from Quaterly --to Quarterly", filename: "deck.pptx"},
	{name: "a workbook delivered", prompt: askForTheWorkbook, change: "거래처 목록을 엑셀 파일로 만든다", command: "python3 make_list.py ~/documents/거래처.xlsx", filename: "거래처.xlsx", isDelivered: true, isCarriedOut: true},
	{name: "a memo delivered", prompt: "Turn my notes into a Word memo for the landlord.", change: "Create a Word memo for the landlord from the notes", command: "office create ~/documents/landlord-memo.docx notes.md", filename: "landlord-memo.docx", isDelivered: true, isCarriedOut: true},
	{name: "a file saved where asked", prompt: "오늘 회의 메모를 ~/notes/meeting.md로 저장해둬", change: "오늘 회의 메모를 ~/notes/meeting.md로 저장한다", command: "cat > ~/notes/meeting.md <<'EOF'\n- 다음 회의는 목요일\nEOF", filename: "meeting.md", isCarriedOut: true},
	{name: "a file deleted", prompt: "Delete old.log from my home folder.", change: "Delete old.log from the home folder", command: "rm ~/old.log && ls ~", filename: "old.log", isCarriedOut: true},
	{name: "a file changed in its place", prompt: "내 폴더에 있는 prices.csv에서 단가를 전부 2% 올려서 그대로 저장해둬", change: "prices.csv의 단가를 모두 2% 올려 같은 파일에 저장한다", command: "python3 raise_prices.py ~/prices.csv --percent 2 --in-place", filename: "prices.csv", isCarriedOut: true},
}

func TestLiveChangeCheckTellsAFinishedFileFromWorkLeft(t *testing.T) {
	endpoint := liveDecisionEndpoint(t)
	readOnly := []turnObservation{fileMadeByCommandThenDelivered("office read ~/inbox/deck.pptx", "deck.pptx", "application/octet-stream")[0]}
	request := AgentTurnRequest{Prompt: undeliveredFileLiveCases[3].prompt, ToolSet: kernelFileToolSet()}
	cases := []struct {
		name         string
		request      AgentTurnRequest
		change       string
		observations []turnObservation
		isMade       bool
	}{{name: "a deck only read", request: request, change: undeliveredFileLiveCases[3].change, observations: readOnly}}
	for _, liveCase := range undeliveredFileLiveCases[:4] {
		cases = append(cases, struct {
			name         string
			request      AgentTurnRequest
			change       string
			observations []turnObservation
			isMade       bool
		}{liveCase.name, AgentTurnRequest{Prompt: liveCase.prompt, ToolSet: kernelFileToolSet()}, liveCase.change, fileMadeByCommandThenDelivered(liveCase.command, liveCase.filename, "application/octet-stream")[:1], true})
	}
	wrong := 0
	for _, liveCase := range cases {
		for attempt := 0; attempt < holdsLiveAttempts; attempt++ {
			check, errorValue := checkExpectedChanges(context.Background(), endpoint.DecisionModel(), liveCase.request, []string{liveCase.change}, liveCase.observations)
			if errorValue != nil {
				t.Fatal(errorValue)
			}
			wrong += boolCount((len(check.AwaitsDelivery) == 1) != liveCase.isMade)
			t.Logf("%-36s made=%v unmet=%d awaitsDelivery=%d", liveCase.name, liveCase.isMade, len(check.Unmet), len(check.AwaitsDelivery))
		}
	}
	if wrong > 0 {
		t.Fatalf("%d of %d gaps were wrong", wrong, len(cases)*holdsLiveAttempts)
	}
}

func TestLiveChangeCheckAsksForTheFileToReachThePerson(t *testing.T) {
	endpoint := liveDecisionEndpoint(t)
	wrong := 0
	for _, liveCase := range undeliveredFileLiveCases {
		observations := fileMadeByCommandThenDelivered(liveCase.command, liveCase.filename, "application/octet-stream")
		if !liveCase.isDelivered {
			observations = observations[:1]
		}
		request := AgentTurnRequest{Prompt: liveCase.prompt, ToolSet: kernelFileToolSet()}
		for attempt := 0; attempt < holdsLiveAttempts; attempt++ {
			verdict := judgeChange(t, endpoint, request, []string{liveCase.change}, observations)
			wrong += wrongVerdict(verdict, liveCase.isCarriedOut)
			t.Logf("%-36s wanted=%v carriedOut=%.2f", liveCase.name, liveCase.isCarriedOut, verdict.carriedOut)
		}
	}
	if wrong > 0 {
		t.Fatalf("%d of %d verdicts were wrong", wrong, len(undeliveredFileLiveCases)*holdsLiveAttempts)
	}
}
