package loop

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

// Regression guard for a device incident: a legitimate artifact task
// ("rebuild the IR deck") was blocked with "required evidence must name a
// registered native tool or capability operation" because file_read's
// Availability had been set to denied, which made IsAllowed report it as
// hidden. Kernel tools are always model-callable; the permission boundary is
// enforced at execution (POSIX/policy), never by hiding the tool from the
// model.
func TestKernelToolsStayExposedEvenWhenAvailabilityDenied(t *testing.T) {
	deniedTool := func(name string) toolcontract.BoundTool {
		definition := testToolDescriptor(name)
		definition.Description = name
		return toolcontract.BoundTool{
			Definition:   definition,
			Availability: toolcontract.ToolAvailability{Status: toolcontract.ToolAvailabilityDenied, Reason: "policy"},
			Handler: func(context.Context, toolcontract.ToolInvocation) (toolcontract.ToolResult, error) {
				return testToolSuccess("ok"), nil
			},
		}
	}

	toolSet := toolcontract.NewToolSet(append(append([]string{}, testBuiltInToolNames()...), "domain_op"))
	for _, kernelToolName := range []string{toolcontract.FileReadToolName, toolcontract.FileDeliverToolName, toolcontract.BashToolName} {
		toolSet.RegisterBoundTool(deniedTool(kernelToolName))
		if !toolSet.IsAllowed(kernelToolName) {
			t.Fatalf("%s must stay exposed even with denied availability", kernelToolName)
		}
		if !turnclassification.ToolCanBeCalledOrExposed(toolSet, kernelToolName) {
			t.Fatalf("%s must stay callable even with denied availability", kernelToolName)
		}
	}

	// Control: a non-kernel domain tool with denied availability stays hidden;
	// the always-exposed rule is scoped to kernel tools.
	toolSet.RegisterBoundTool(deniedTool("domain.op"))
	if toolSet.IsAllowed("domain.op") {
		t.Fatal("non-kernel tool with denied availability must stay hidden")
	}
}
