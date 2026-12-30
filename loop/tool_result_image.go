package loop

import (
	"context"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

// An image the agent read is carried to the model as bytes, and those bytes are
// deliberately not written to the task ledger — the picture is already there
// once, in the tool result that produced it. So a turn that comes back from an
// approval pause or a restart holds the attachment without its content, and the
// model would be told about a picture it cannot see. The file the tool read is
// still where it was: this reads it again.
type ToolResultImageSource interface {
	LoadImageContentBase64(ctx context.Context, taskRunID string, devicePath string) (string, error)
}

type imageRehydrationOutcome struct {
	DevicePath string
	Failure    string
}

func rehydrateImageAttachments(
	ctx context.Context,
	taskRunID string,
	observations []turnObservation,
	contextWindowTokens int,
	source ToolResultImageSource,
) []imageRehydrationOutcome {
	if source == nil {
		return nil
	}
	outcomes := []imageRehydrationOutcome{}
	budget := imageBudgetTokens(contextWindowTokens)
	shownImages, shownTokens := 0, 0
	for _, observation := range slices.Backward(observations) {
		if shownTokens > budget && shownImages >= maxProgressObservations {
			break
		}
		outcomes = append(outcomes, rehydrateObservation(ctx, taskRunID, observation, source)...)
		shownImages += countImageAttachments(observation)
		shownTokens += observationImageTokens(observation)
	}
	slices.Reverse(outcomes)
	return outcomes
}

func rehydrateObservation(ctx context.Context, taskRunID string, observation turnObservation, source ToolResultImageSource) []imageRehydrationOutcome {
	outcomes := []imageRehydrationOutcome{}
	for index, attachment := range observation.Attachments {
		if !imageAttachmentNeedsItsContent(attachment) {
			continue
		}
		content, failure := loadImageContent(ctx, taskRunID, attachment.DevicePath, source)
		observation.Attachments[index].ContentBase64 = content
		outcomes = append(outcomes, imageRehydrationOutcome{DevicePath: attachment.DevicePath, Failure: failure})
	}
	slices.Reverse(outcomes)
	return outcomes
}

func loadImageContent(ctx context.Context, taskRunID string, devicePath string, source ToolResultImageSource) (string, string) {
	content, errorValue := source.LoadImageContentBase64(ctx, taskRunID, strings.TrimSpace(devicePath))
	if errorValue != nil {
		return "", errorValue.Error()
	}
	if strings.TrimSpace(content) == "" {
		return "", "the file held no content"
	}
	return content, ""
}

func (agentTurnRunner *AgentTurnRunner) bringBackImagesTheTurnAlreadyRead(
	ctx context.Context,
	taskRunID string,
	observations []turnObservation,
) {
	outcomes := rehydrateImageAttachments(ctx, taskRunID, observations, agentTurnRunner.options.ContextWindowTokens, agentTurnRunner.toolResultImageSource)
	if len(outcomes) == 0 {
		return
	}
	broughtBack := []string{}
	lost := []map[string]string{}
	for _, outcome := range outcomes {
		if outcome.Failure == "" {
			broughtBack = append(broughtBack, outcome.DevicePath)
			continue
		}
		lost = append(lost, map[string]string{"devicePath": outcome.DevicePath, "reason": outcome.Failure})
	}
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentToolResultImagesRestored, marshalEventBody(map[string]any{
		"broughtBack": broughtBack,
		"lost":        lost,
	}))
}

func imageAttachmentNeedsItsContent(attachment toolcontract.FileAttachment) bool {
	return isImageAttachment(attachment) && strings.TrimSpace(attachment.ContentBase64) == "" && strings.TrimSpace(attachment.DevicePath) != ""
}
