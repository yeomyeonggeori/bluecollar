package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/messageimages"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func imagesOfThePerson(count int) []AgentPart {
	parts := []AgentPart{}
	for index := range count {
		parts = append(parts, AgentPart{Type: AgentPartTypeImage, Image: &AgentImagePart{MimeType: "image/png", DataBase64: "aGVsbG8=", Filename: fmt.Sprintf("person-%d.png", index+1)}})
	}
	return parts
}

func smallImageObservations(t *testing.T, count int) []turnObservation {
	t.Helper()
	smallImage := encodedImageOf(t, 320, 240)
	observations := observationsCarryingImages(count)
	for index := range observations {
		attachment := &observations[index].Attachments[0]
		attachment.ContentBase64 = smallImage
		attachment.DevicePath = "/" + attachment.Filename
	}
	return observations
}

func imagesIn(messages []model.ChatCompletionMessage) []string {
	images := []string{}
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Type == "image" {
				images = append(images, part.Text)
			}
		}
	}
	return images
}

func TestNoRequestCarriesMoreImagesThanAProviderTakes(t *testing.T) {
	observations := smallImageObservations(t, 130)
	for _, attachedCount := range []int{0, 1, 20, 36, 60} {
		for _, contextWindowTokens := range []int{0, 1_000_000} {
			for count := range len(observations) + 1 {
				state := nativeAgentActionTestState()
				state.Options.ContextWindowTokens = contextWindowTokens
				state.Request.InputParts = imagesOfThePerson(attachedCount)
				state.Observations = observations[:count]

				images := imagesIn(nativeAgentActionMessages(state))

				if len(images) > messageimages.MostPerRequest {
					t.Fatalf("%d attached and %d read: %d images in one request", attachedCount, count, len(images))
				}
				if fromThePerson := min(attachedCount, messageimages.MostFromThePerson); fromThePerson > 0 && images[fromThePerson-1] != fmt.Sprintf("person-%d.png", fromThePerson) {
					t.Fatalf("an image of the person left after %d were read: %v", count, images)
				}
				if count > 0 && !strings.HasPrefix(images[len(images)-1], observations[count-1].ObservationID) {
					t.Fatalf("%d attached and %d read: the image just read is not shown", attachedCount, count)
				}
			}
		}
	}
}

func TestImagesPastTheCapLeaveInBatches(t *testing.T) {
	observations := smallImageObservations(t, 130)
	window := imageWindowFor(1_000_000, nil)
	brokenPrefixes := 0
	for count := 2; count <= len(observations); count++ {
		if len(window.shownIn(observations[:count])) <= len(window.shownIn(observations[:count-1])) {
			brokenPrefixes++
		}
	}
	if brokenPrefixes != 4 {
		t.Fatalf("expected 130 images to leave in four batches, got %d", brokenPrefixes)
	}
}

func TestAResultWithMoreImagesThanFitShowsItsFirstOnesAndSaysSo(t *testing.T) {
	state := nativeAgentActionTestState()
	state.Request.InputParts = imagesOfThePerson(10)
	result := smallImageObservations(t, 1)[0]
	for len(result.Attachments) < 60 {
		result.Attachments = append(result.Attachments, result.Attachments[0])
	}
	state.Observations = []turnObservation{result}

	messages := nativeAgentActionMessages(state)

	if count := len(imagesIn(messages)); count != messageimages.MostPerRequest {
		t.Fatalf("expected a full request, got %d images", count)
	}
	if !strings.Contains(joinChatMessageContent(messages), "Only the first 38 of 60 images are shown.") {
		t.Fatal("the model is not told that images are missing")
	}
}

func TestThePersonsImagesPastTheirShareAreNamedAsMissing(t *testing.T) {
	message := userMessageFromPromptAndParts("compare these", imagesOfThePerson(60))
	texts := []string{}
	imageCount := 0
	for _, part := range message.Parts {
		if part.Type == "image" {
			imageCount++
			continue
		}
		texts = append(texts, part.Text)
	}
	if imageCount != messageimages.MostFromThePerson || !strings.Contains(strings.Join(texts, " "), "first 36 of the 60 attached images") {
		t.Fatalf("expected 36 images and a word about the rest, got %d and %v", imageCount, texts)
	}
}

func TestARestartShowsTheSameImagesUnderTheCap(t *testing.T) {
	for _, attachedCount := range []int{0, 20, 60} {
		for _, readCount := range []int{30, 70, 125} {
			state := nativeAgentActionTestState()
			state.Request.InputParts = imagesOfThePerson(attachedCount)
			state.Observations = smallImageObservations(t, readCount)
			before, _ := json.Marshal(nativeAgentActionMessages(state))

			contentByDevicePath := map[string]string{}
			for index := range state.Observations {
				attachment := &state.Observations[index].Attachments[0]
				contentByDevicePath[attachment.DevicePath] = attachment.ContentBase64
				attachment.ContentBase64 = ""
			}
			rehydrateImageAttachments(context.Background(), "task-1", state.Observations, state.imageWindow(), &imageSourceHolding{contentByDevicePath: contentByDevicePath})
			after, _ := json.Marshal(nativeAgentActionMessages(state))

			if string(before) != string(after) {
				t.Fatalf("%d attached and %d read: a restart changed the request", attachedCount, readCount)
			}
		}
	}
}

func TestTheLegacyPromptStaysUnderTheCap(t *testing.T) {
	request := AgentTurnRequest{Prompt: "look", InputParts: imagesOfThePerson(60), ToolSet: toolcontract.NewToolSet(nil)}
	messages := (PromptAssembler{}).BuildTurnMessages(request, smallImageObservations(t, 130), "", "")
	imageCount := 0
	for _, message := range messages {
		for _, part := range message.Parts {
			if part.Type == "image" {
				imageCount++
			}
		}
	}
	if imageCount > messageimages.MostPerRequest {
		t.Fatalf("%d images in one request", imageCount)
	}
}
