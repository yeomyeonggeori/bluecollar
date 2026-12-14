package loop

import (
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func observationCarryingAnImage(observationID string) turnObservation {
	return turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: observationID},
		Action:         "continue",
		Tool:           toolcontract.ImageReadToolName,
		Attachments: []toolcontract.FileAttachment{{
			Filename:      observationID + ".png",
			ContentType:   "image/png",
			ContentBase64: "aGVsbG8=",
		}},
	}
}

func TestAnImageStopsBeingResentOnceItLeavesTheWindow(t *testing.T) {
	observations := []turnObservation{observationCarryingAnImage("obs-001")}
	for range maxProgressObservations + 4 {
		observations = append(observations, turnObservation{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-filler"}, Action: "continue", Tool: toolcontract.BashToolName})
	}

	message := toolResultImageContextMessage(observations)

	if len(message.Parts) != 0 {
		t.Fatalf("an image the run moved on from was still being paid for on every later turn, got %d parts", len(message.Parts))
	}
}

func TestAnImageStaysWhileTheWorkIsStillAboutIt(t *testing.T) {
	observations := []turnObservation{
		{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001"}, Action: "continue", Tool: toolcontract.BashToolName},
		observationCarryingAnImage("obs-002"),
	}

	message := toolResultImageContextMessage(observations)

	if len(message.Parts) != 1 {
		t.Fatalf("the agent asked to look at this image and has to be able to see it, got %d parts", len(message.Parts))
	}
}

func messagesBeforeRuntimeState(t *testing.T, state agentTaskState) []model.ChatCompletionMessage {
	t.Helper()
	messages := nativeAgentActionRequestFor(t, state).Messages
	return messages[:len(messages)-1]
}

func TestAnImageKeepsItsPlaceWhileTheTranscriptGrows(t *testing.T) {
	state := nativeAgentActionTestState()
	image := observationCarryingAnImage("obs-001")
	image.Output.Content = "read the image"
	state.Observations = []turnObservation{image}
	earlier := messagesBeforeRuntimeState(t, state)

	state.Observations = append(state.Observations, newContentObservation("obs-002", "continue", toolcontract.BashToolName, "world"))
	later := messagesBeforeRuntimeState(t, state)

	earlierPrefix, _ := json.Marshal(earlier)
	laterPrefix, _ := json.Marshal(later[:len(earlier)])
	if string(earlierPrefix) != string(laterPrefix) {
		t.Fatalf("an image that moves leaves every later message out of the cached prefix:\nearlier=%s\nlater=%s", earlierPrefix, laterPrefix)
	}
	if shown := earlier[len(earlier)-1]; len(shown.Parts) != 1 {
		t.Fatalf("expected the image right after the result that produced it, got %+v", shown)
	}
}
