package loop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/messageimages"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type imageWindow struct {
	most         int
	budgetTokens int
}

func imageWindowFor(contextWindowTokens int, inputParts []AgentPart) imageWindow {
	fromThePerson := min(len(messageimages.ImagePartsOf(inputParts)), messageimages.MostFromThePerson)
	return imageWindow{
		most:         messageimages.MostPerRequest - fromThePerson,
		budgetTokens: compactionTriggerTokenThreshold(contextWindowTokens) / 2,
	}
}

func (state agentTaskState) imageWindow() imageWindow {
	return imageWindowFor(state.Options.ContextWindowTokens, state.Request.InputParts)
}

func (window imageWindow) shownIn(observations []turnObservation) []turnObservation {
	firstShown, shownImages, shownTokens := 0, 0, 0
	for index, observation := range observations {
		shownImages += window.countImages(observation)
		shownTokens += observationImageTokens(observation)
		isLeaving := window.batchLeaving(shownImages, shownTokens)
		for isLeaving(shownImages, shownTokens) && firstShown < index {
			shownImages -= window.countImages(observations[firstShown])
			shownTokens -= observationImageTokens(observations[firstShown])
			firstShown++
		}
	}
	return observations[firstShown:]
}

func (window imageWindow) batchLeaving(shownImages int, shownTokens int) func(int, int) bool {
	isOverCount := shownImages > window.most
	isOverBudget := shownTokens > window.budgetTokens && shownImages > maxProgressObservations
	return func(images int, tokens int) bool {
		return isOverCount && images > window.most/2 ||
			isOverBudget && tokens > window.budgetTokens/2 && images > maxProgressObservations/2
	}
}

func (window imageWindow) isFilledBy(images int, tokens int) bool {
	return images >= window.most || tokens > window.budgetTokens && images >= maxProgressObservations
}

func (window imageWindow) countImages(observation turnObservation) int {
	return min(countImageAttachments(observation), window.most)
}

func shownInputParts(inputParts []AgentPart) []AgentPart {
	imageCount := len(messageimages.ImagePartsOf(inputParts))
	if imageCount <= messageimages.MostFromThePerson {
		return inputParts
	}
	shown := messageimages.WithFirstImages(inputParts, messageimages.MostFromThePerson)
	return append(shown, TextAgentPart(fmt.Sprintf("Only the first %d of the %d attached images are shown here.", messageimages.MostFromThePerson, imageCount)))
}

func observationImageTokens(observation turnObservation) int {
	tokens := 0
	for _, attachment := range observation.Attachments {
		if isImageAttachment(attachment) {
			tokens += imageTokens(strings.TrimSpace(attachment.ContentBase64))
		}
	}
	return tokens
}

// Decided on the whole history, before anything is trimmed from it, so that trimming a later
// step never makes room for an image the model already stopped seeing.
func (window imageWindow) withoutImagesThatLeft(observations []turnObservation) []turnObservation {
	shown := append([]turnObservation{}, observations...)
	leftCount := len(observations) - len(window.shownIn(observations))
	for index := range shown[:leftCount] {
		shown[index].Attachments = slices.DeleteFunc(append([]toolcontract.FileAttachment{}, shown[index].Attachments...), isImageAttachment)
	}
	return shown
}

func countImageAttachments(observation turnObservation) int {
	count := 0
	for _, attachment := range observation.Attachments {
		if isImageAttachment(attachment) {
			count++
		}
	}
	return count
}

func isImageAttachment(attachment toolcontract.FileAttachment) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(attachment.ContentType)), "image/")
}

func toolResultImageContextMessage(observations []turnObservation, most int) model.Message {
	message := model.Message{Role: "user"}
	for _, observation := range observations {
		for index, attachment := range observation.Attachments {
			if !isImageAttachment(attachment) || strings.TrimSpace(attachment.ContentBase64) == "" {
				continue
			}
			message.Parts = append(message.Parts, model.MessagePart{
				Type:       "image",
				MimeType:   strings.TrimSpace(attachment.ContentType),
				DataBase64: strings.TrimSpace(attachment.ContentBase64),
				Text:       observation.ObservationID + ":" + fmt.Sprintf("%d", index),
			})
		}
	}
	if len(message.Parts) == 0 {
		return model.Message{}
	}
	message.Content = "Tool result images for the next answer. Inspect these image parts directly; do not infer visual details from filenames or progress text."
	if imageCount := len(message.Parts); imageCount > most {
		message.Parts = message.Parts[:most]
		message.Content += fmt.Sprintf(" Only the first %d of %d images are shown.", most, imageCount)
	}
	return message
}
