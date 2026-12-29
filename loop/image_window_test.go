package loop

import (
	"encoding/json"
	"fmt"
	"strings"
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

func observationsCarryingImages(count int) []turnObservation {
	observations := []turnObservation{}
	for index := range count {
		observation := observationCarryingAnImage(fmt.Sprintf("obs-%03d", index+1))
		observation.Output.Content = "read the image"
		observations = append(observations, observation)
	}
	return observations
}

func TestTheImagesShownStayWithinTheirShareOfTheContext(t *testing.T) {
	for _, contextWindowTokens := range []int{0, 100_000, 272_000} {
		maximum := maximumShownImages(contextWindowTokens)
		for count := 1; count <= maximum*4; count++ {
			observations := observationsCarryingImages(count)
			shown := observationsShowingTheirImages(observations, contextWindowTokens)
			if len(shown) > maximum {
				t.Fatalf("%d of %d images shown in a window of %d tokens", len(shown), count, contextWindowTokens)
			}
			if len(shown) < min(count, maximum/2) {
				t.Fatalf("only %d of %d images left to work from", len(shown), count)
			}
			if shown[len(shown)-1].ObservationID != observations[count-1].ObservationID {
				t.Fatal("the image just read has to be shown")
			}
		}
	}
}

func TestImagesLeaveTheTranscriptInBatches(t *testing.T) {
	const imageCount, contextWindowTokens = 60, 272_000
	observations := observationsCarryingImages(imageCount)
	brokenPrefixes := 0
	for count := 2; count <= imageCount; count++ {
		earlier, _ := json.Marshal(toolCallTranscript(observations[:count-1], contextWindowTokens, nil))
		later, _ := json.Marshal(toolCallTranscript(observations[:count], contextWindowTokens, nil))
		if !strings.HasPrefix(string(later), strings.TrimSuffix(string(earlier), "]")) {
			brokenPrefixes++
		}
	}

	if brokenPrefixes > 4 {
		t.Fatalf("dropping images one at a time resends the transcript at full price on every call: %d of %d calls", brokenPrefixes, imageCount)
	}
}

func TestAnImageStaysWhileTheWorkIsStillAboutIt(t *testing.T) {
	observations := []turnObservation{
		{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001"}, Action: "continue", Tool: toolcontract.BashToolName},
		observationCarryingAnImage("obs-002"),
	}

	message := toolResultImageContextMessage(observationsShowingTheirImages(observations, 0))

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

	earlierPrefix, _ := json.Marshal(withoutPrefixMarks(earlier))
	laterPrefix, _ := json.Marshal(withoutPrefixMarks(later[:len(earlier)]))
	if string(earlierPrefix) != string(laterPrefix) {
		t.Fatalf("an image that moves leaves every later message out of the cached prefix:\nearlier=%s\nlater=%s", earlierPrefix, laterPrefix)
	}
	if shown := earlier[len(earlier)-1]; len(shown.Parts) != 1 {
		t.Fatalf("expected the image right after the result that produced it, got %+v", shown)
	}
}
