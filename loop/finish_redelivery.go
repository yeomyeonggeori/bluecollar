package loop

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func (agentTurnRunner *AgentTurnRunner) deliverFinishAttachments(ctx context.Context, taskRunID string, request AgentTurnRequest, state *agentTaskState, successfulToolCalls map[string]turnObservation, actionDocument turnActionDocument) bool {
	if _, isDelivered := agentTurnRunner.deliverReplyAttachments(ctx, taskRunID, request, state, successfulToolCalls, actionDocument); !isDelivered {
		return false
	}
	return agentTurnRunner.redeliverFilesChangeableSinceDelivery(ctx, taskRunID, request, state, successfulToolCalls, actionDocument)
}

func (agentTurnRunner *AgentTurnRunner) redeliverFilesChangeableSinceDelivery(ctx context.Context, taskRunID string, request AgentTurnRequest, state *agentTaskState, successfulToolCalls map[string]turnObservation, actionDocument turnActionDocument) bool {
	changeable := stagedFilesChangeableSinceDelivery(state.Request.ToolSet, state.Observations, state.DeliveredAttachmentPaths)
	if len(changeable) == 0 {
		return true
	}
	redelivery := actionDocument
	redelivery.Attachments = replyAttachmentsOf(changeable)
	_, isRedelivered := agentTurnRunner.deliverReplyAttachments(ctx, taskRunID, request, state, successfulToolCalls, redelivery)
	return isRedelivered
}

func stagedFilesChangeableSinceDelivery(toolSet *toolcontract.ToolSet, observations []turnObservation, deliveredPaths []string) []toolcontract.FileAttachment {
	changeable := []toolcontract.FileAttachment{}
	for _, attachment := range undeliveredStagedAttachments(observations, deliveredPaths) {
		deliveryIndex := latestDeliveryIndex(observations, attachment.DevicePath)
		if anyChangeableCallAfter(toolSet, observations, deliveryIndex) {
			changeable = append(changeable, attachment)
		}
	}
	return changeable
}

func standingDelivery(toolSet *toolcontract.ToolSet, observations []turnObservation, deliveryInput json.RawMessage) (turnObservation, bool) {
	for index := len(observations) - 1; index >= 0; index-- {
		observation := observations[index]
		if callCouldChangeFiles(toolSet, observation) {
			return turnObservation{}, false
		}
		if toolexposure.IsArtifactDeliveryTool(observation.Tool) {
			return observation, !observation.Failed() && observation.ToolInputKey == canonicalToolCallKey(toolcontract.FileDeliverToolName, deliveryInput)
		}
	}
	return turnObservation{}, false
}

func latestDeliveryIndex(observations []turnObservation, devicePath string) int {
	for index := len(observations) - 1; index >= 0; index-- {
		observation := observations[index]
		if toolexposure.IsArtifactDeliveryTool(observation.Tool) && !observation.Failed() && hasAttachmentDevicePath(observation.Attachments, devicePath) {
			return index
		}
	}
	return len(observations)
}

func anyChangeableCallAfter(toolSet *toolcontract.ToolSet, observations []turnObservation, index int) bool {
	for _, observation := range observations[min(index+1, len(observations)):] {
		if callCouldChangeFiles(toolSet, observation) {
			return true
		}
	}
	return false
}

func callCouldChangeFiles(toolSet *toolcontract.ToolSet, observation turnObservation) bool {
	if observation.ToolIsReadOnly || toolexposure.IsArtifactDeliveryTool(observation.Tool) || callWasRefusedBeforeRunning(observation) {
		return false
	}
	definition, isFound := toolSet.ToolDefinition(observation.Tool)
	return isFound && ToolDefinitionRequiresSideEffectEvidence(definition)
}

func callWasRefusedBeforeRunning(observation turnObservation) bool {
	return observation.Failure != nil && observation.Failure.Kind == toolcontract.FailurePolicyBlocked
}

func replyAttachmentsOf(attachments []toolcontract.FileAttachment) []replyAttachment {
	files := make([]replyAttachment, 0, len(attachments))
	for _, attachment := range attachments {
		files = append(files, replyAttachment{Path: strings.TrimSpace(attachment.DevicePath), Filename: strings.TrimSpace(attachment.Filename)})
	}
	return files
}
