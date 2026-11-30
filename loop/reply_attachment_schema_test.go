package loop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const deliveringToolPathMeaning = "the meaning the delivering tool gives its path"

func toolSetDeliveringFiles(t *testing.T) *toolcontract.ToolSet {
	t.Helper()
	toolSet := newTestToolSet([]string{toolcontract.BashToolName})
	errorValue := registerTestTool(toolSet, toolcontract.ToolDefinition{
		Name:        toolcontract.FileDeliverToolName,
		Visibility:  toolcontract.ToolVisibilityInternal,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"files":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string","description":"` + deliveringToolPathMeaning + `"},"filename":{"type":"string"}},"required":["path"],"additionalProperties":false}}},"additionalProperties":false}`),
	}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
		return testToolSuccess("delivered"), nil
	})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return toolSet
}

func replyAttachmentPathDescription(t *testing.T, toolSet *toolcontract.ToolSet) string {
	t.Helper()
	tools := actionToolsForToolSet(t, toolSet, actionMenu{canReply: true, canAttachFiles: isToolCallable(toolSet, toolcontract.FileDeliverToolName)})
	replyProperties := mapFromAny(actionToolParameters(t, tools, "reply")["properties"])
	attachmentItems := mapFromAny(mapFromAny(replyProperties["attachments"])["items"])
	pathSchema := mapFromAny(mapFromAny(attachmentItems["properties"])["path"])
	description, isText := pathSchema["description"].(string)
	if !isText {
		t.Fatalf("expected the reply's attachment path to be described, got %+v", replyProperties)
	}
	return description
}

func TestAReplysAttachmentPathMeansWhatTheDeliveringToolSaysItMeans(t *testing.T) {
	description := replyAttachmentPathDescription(t, toolSetDeliveringFiles(t))

	if description != deliveringToolPathMeaning {
		t.Fatalf("a reply's attachment is delivered by %s, so its path must be described the way that tool describes it, got %q", toolcontract.FileDeliverToolName, description)
	}
}
