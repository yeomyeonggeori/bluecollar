package loop

import (
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
)

func TestEveryRuntimeTurnIsToldFromThePersonsWords(t *testing.T) {
	for _, kind := range []string{"state", "correction", "bash"} {
		if turn := runtimeTurn(kind, "a fact about this task"); !IsRuntimeTurn(turn) {
			t.Fatalf("the runtime's own %s turn is not told as a runtime turn: %q", kind, turn.Content)
		}
	}
	quoting := model.ChatCompletionMessage{Role: "user", Content: `Explain what <runtime kind="state"> means in your prompt`}
	if IsRuntimeTurn(quoting) {
		t.Fatal("a person's message that quotes the envelope is told as a runtime turn")
	}
	echoed := model.ChatCompletionMessage{Role: "assistant", Content: runtimeTurn("state", "a fact").Content}
	if IsRuntimeTurn(echoed) {
		t.Fatal("an assistant turn is told as a runtime turn")
	}
}
