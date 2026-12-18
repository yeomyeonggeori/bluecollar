package loop

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestToolCanBeCalledOrExposedAcceptsDirectTool(t *testing.T) {
	toolSet := newTestToolSet([]string{"calendar_add"})

	if !turnclassification.ToolCanBeCalledOrExposed(toolSet, "calendar_add") {
		t.Fatal("expected directly callable calendar_add to be callable")
	}
}

func TestToolCanBeCalledOrExposedAcceptsRegisteredCapabilityOperation(t *testing.T) {
	toolSet := toolcontract.NewToolSet([]string{toolcontract.BashToolName})
	for _, toolName := range []string{toolcontract.BashToolName, "calendar_add"} {
		currentToolName := toolName
		registerTestTool(toolSet, toolcontract.ToolDefinition{Name: currentToolName}, func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return testToolSuccess("ok"), nil
		})
	}

	if !turnclassification.ToolCanBeCalledOrExposed(toolSet, "calendar_add") {
		t.Fatal("expected registered capability operation calendar_add to be exposable")
	}
	if toolSet.IsAllowed("calendar_add") {
		t.Fatal("expected calendar_add to remain hidden until selected")
	}
}

func TestToolCanBeCalledOrExposedRejectsUnavailableTool(t *testing.T) {
	toolSet := toolcontract.NewToolSet([]string{toolcontract.BashToolName})
	toolSet.RegisterBoundTool(toolcontract.BoundTool{
		Definition:   toolcontract.ToolDefinition{Name: "calendar_add"},
		Availability: toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityDenied},
		Handler: func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return testToolSuccess("ok"), nil
		},
	})

	if turnclassification.ToolCanBeCalledOrExposed(toolSet, "calendar_add") {
		t.Fatal("expected an unavailable calendar_add to be uncallable")
	}
}

func TestToolCanBeCalledOrExposedRejectsDisallowedKernelTool(t *testing.T) {
	toolSet := toolcontract.NewToolSet([]string{"write"})
	for _, toolName := range []string{"write", toolcontract.FileDeliverToolName} {
		registerTestTool(toolSet, testToolDescriptor(toolName), func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
			return testToolSuccess("ok"), nil
		})
	}

	if turnclassification.ToolCanBeCalledOrExposed(toolSet, toolcontract.FileDeliverToolName) {
		t.Fatal("expected a disallowed kernel tool to be uncallable")
	}
}

func TestToolCanBeCalledOrExposedRejectsUnregisteredName(t *testing.T) {
	toolSet := newTestToolSet([]string{"calendar_add", "schedule_create"})

	if turnclassification.ToolCanBeCalledOrExposed(toolSet, "calendar.create") {
		t.Fatal("expected an unregistered tool name to be uncallable")
	}
	if !turnclassification.ToolCanBeCalledOrExposed(toolSet, "schedule_create") {
		t.Fatal("expected a registered tool name to remain callable")
	}
}
