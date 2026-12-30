package loop

import (
	"context"
	"testing"
	"time"

	"github.com/yeomyeonggeori/bluecollar/messageimages"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func refusedDeliveryWithAPicture() toolcontract.ToolResult {
	result := toolcontract.ToolFailureResult(toolcontract.FailureInvalidInput, toolcontract.FailureCodes.InvalidInput, toolcontract.FileDeliverToolName, "deck.pptx was not delivered: picture 1 is page 3")
	result.Attachments = []toolcontract.FileAttachment{
		{DevicePath: "/workspace/page-003.png", Filename: "page-003.png", ContentType: "image/png", ContentBase64: "aGVsbG8="},
		{DevicePath: "/workspace/deck.pptx", Filename: "deck.pptx", ContentType: "application/vnd.openxmlformats-officedocument.presentationml.presentation", ContentBase64: "aGVsbG8="},
	}
	return result
}

func TestAFailedResultShowsTheModelItsPicturesAndStagesNothing(t *testing.T) {
	services := newTurnRunnerTestServices(&sequenceLanguageModel{}, TurnOptions{})

	observation := services.runner.saveToolObservation(context.Background(), "run-1", "obs-1", "", "", "", toolcontract.FileDeliverToolName, "tool-1", nil, "", "key", refusedDeliveryWithAPicture(), false, "", time.Time{}, 0)

	if !observation.Failed() || len(observation.Attachments) != 1 || observation.Attachments[0].Filename != "page-003.png" {
		t.Fatalf("expected the refusal to keep its picture alone, got %+v", observation.Attachments)
	}
	if parts := toolResultImageContextMessage([]turnObservation{observation}, messageimages.MostPerRequest).Parts; len(parts) != 1 || parts[0].DataBase64 != "aGVsbG8=" {
		t.Fatalf("the picture did not reach the model: %+v", parts)
	}
	if staged := undeliveredStagedAttachments([]turnObservation{observation}, nil); len(staged) != 0 {
		t.Fatalf("a picture of a refused file was staged for the person: %+v", staged)
	}
	if attachments := attachmentsFromObservations([]turnObservation{observation}); len(attachments) != 0 {
		t.Fatalf("a refused delivery left attachments on the turn: %+v", attachments)
	}
}

func TestAPictureOnAFailedResultIsNotProgress(t *testing.T) {
	services := newTurnRunnerTestServices(&sequenceLanguageModel{}, TurnOptions{})
	observation := services.runner.saveToolObservation(context.Background(), "run-1", "obs-1", "", "", "", toolcontract.FileDeliverToolName, "tool-1", nil, "", "key", refusedDeliveryWithAPicture(), false, "", time.Time{}, 0)

	for _, event := range progressEvents([]turnObservation{observation}) {
		if event.Kind == "attachment" {
			t.Fatalf("a refusal counted as progress: %+v", event)
		}
	}
}
