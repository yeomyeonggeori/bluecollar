package loop

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"strconv"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var updateActionToolsGolden = flag.Bool("update-action-tools", false, "rewrite testdata/agent-action-tools.golden.json from the current builder")

const actionToolsGoldenPath = "testdata/agent-action-tools.golden.json"

type actionToolsCase struct {
	allowQualityCriteria bool
	hasFailureDebt       bool
	allowFail            bool
	allowReply           bool
	allowAttachments     bool
	citableEvidenceIDs   []string
}

func (testCase actionToolsCase) name() string {
	return "quality=" + strconv.FormatBool(testCase.allowQualityCriteria) +
		" debt=" + strconv.FormatBool(testCase.hasFailureDebt) +
		" fail=" + strconv.FormatBool(testCase.allowFail) +
		" reply=" + strconv.FormatBool(testCase.allowReply) +
		" attachments=" + strconv.FormatBool(testCase.allowAttachments) +
		" evidence=" + strconv.Itoa(len(testCase.citableEvidenceIDs))
}

func everyActionToolsCase() []actionToolsCase {
	cases := []actionToolsCase{}
	for flags := 0; flags < 64; flags++ {
		testCase := actionToolsCase{
			allowQualityCriteria: flags&1 != 0,
			hasFailureDebt:       flags&2 != 0,
			allowFail:            flags&4 != 0,
			allowReply:           flags&8 != 0,
			allowAttachments:     flags&16 != 0,
		}
		if flags&32 != 0 {
			testCase.citableEvidenceIDs = []string{"observation-1", "observation-2"}
		}
		cases = append(cases, testCase)
	}
	return cases
}

func goldenFileDeliverDefinition() toolcontract.ToolDefinition {
	return toolcontract.ToolDefinition{
		Name:        toolcontract.FileDeliverToolName,
		Description: "Deliver files to a person.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"files":{"type":"array","items":{"type":"object","properties":{"path":{"type":"string","description":"Path of a file on disk."},"filename":{"type":"string","description":"Name the person sees."}},"required":["path"],"additionalProperties":false}}},"required":["files"],"additionalProperties":false}`),
	}
}

func goldenEdgeToolDefinitions() []toolcontract.ToolDefinition {
	return []toolcontract.ToolDefinition{
		{Name: "counted_tool", Description: "Takes a count.", InputSchema: json.RawMessage(`{"type":"object","properties":{"count":{"type":"integer","minimum":1},"label":{"type":"string","description":"a <b> & c"}},"required":["count"],"additionalProperties":false}`)},
		{Name: "argumentless_tool", Description: "Takes nothing.", InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`)},
		{Name: "reasoning_tool", Description: "Has its own reasoning field.", InputSchema: json.RawMessage(`{"type":"object","properties":{"reasoning":{"type":"integer"},"topic":{"type":"string"}},"required":["reasoning","topic"],"additionalProperties":false}`)},
		{Name: "array_root_tool", Description: "Is not an object.", InputSchema: json.RawMessage(`{"type":"array"}`)},
		{Name: "schemaless_tool", Description: "Has no schema."},
	}
}

func goldenToolDefinitions(t *testing.T) []toolcontract.ToolDefinition {
	t.Helper()
	document, errorValue := os.ReadFile("testdata/capability-tools.json")
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	var catalog struct {
		Tools []struct {
			ModelName   string          `json:"modelName"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if errorValue := json.Unmarshal(document, &catalog); errorValue != nil {
		t.Fatal(errorValue)
	}
	toolDefinitions := []toolcontract.ToolDefinition{goldenFileDeliverDefinition()}
	for _, tool := range catalog.Tools {
		toolDefinitions = append(toolDefinitions, toolcontract.ToolDefinition{Name: tool.ModelName, Description: tool.Description, InputSchema: tool.InputSchema})
	}
	return append(toolDefinitions, goldenEdgeToolDefinitions()...)
}

func goldenActionTools(t *testing.T, toolDefinitions []toolcontract.ToolDefinition, testCase actionToolsCase) []model.ChatCompletionTool {
	t.Helper()
	tools, errorValue := agentActionTools(goldenFileDeliverDefinition(), toolDefinitions, testCase.citableEvidenceIDs, testCase.allowQualityCriteria, testCase.hasFailureDebt, testCase.allowAttachments, testCase.allowFail, testCase.allowReply)
	if errorValue != nil {
		t.Fatalf("%s: %v", testCase.name(), errorValue)
	}
	return tools
}

type actionToolsGolden struct {
	ToolTools    []json.RawMessage            `json:"toolTools"`
	ControlTools map[string][]json.RawMessage `json:"controlTools"`
}

func renderActionToolsGolden(t *testing.T) []byte {
	t.Helper()
	toolDefinitions := goldenToolDefinitions(t)
	golden := actionToolsGolden{ControlTools: map[string][]json.RawMessage{}}
	cases := append(everyActionToolsCase(), actionToolsCase{})
	for index, testCase := range cases {
		caseToolDefinitions := toolDefinitions
		caseName := testCase.name()
		if index == len(cases)-1 {
			caseToolDefinitions = nil
			caseName = "no tools"
		}
		controlTools, toolTools := splitControlTools(t, goldenActionTools(t, caseToolDefinitions, testCase))
		golden.ControlTools[caseName] = controlTools
		if caseToolDefinitions == nil {
			continue
		}
		if golden.ToolTools == nil {
			golden.ToolTools = toolTools
			continue
		}
		if !equalRawLists(golden.ToolTools, toolTools) {
			t.Fatalf("%s: the tools built from tool definitions depend on the case flags", caseName)
		}
	}
	document, errorValue := json.MarshalIndent(golden, "", " ")
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return append(document, '\n')
}

func splitControlTools(t *testing.T, tools []model.ChatCompletionTool) ([]json.RawMessage, []json.RawMessage) {
	t.Helper()
	controlTools, toolTools := []json.RawMessage{}, []json.RawMessage{}
	isPastControlTools := false
	for _, tool := range tools {
		document, errorValue := json.Marshal(tool)
		if errorValue != nil {
			t.Fatal(errorValue)
		}
		isControlTool := isNativeTerminalAction(tool.Function.Name) || tool.Function.Name == "delegate"
		if isControlTool && isPastControlTools {
			t.Fatalf("control tool %q comes after a tool built from a definition", tool.Function.Name)
		}
		if isControlTool {
			controlTools = append(controlTools, document)
			continue
		}
		isPastControlTools = true
		toolTools = append(toolTools, document)
	}
	return controlTools, toolTools
}

func equalRawLists(left []json.RawMessage, right []json.RawMessage) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if !bytes.Equal(left[index], right[index]) {
			return false
		}
	}
	return true
}

func TestAgentActionToolsMatchTheRecordedToolList(t *testing.T) {
	rendered := renderActionToolsGolden(t)
	if *updateActionToolsGolden {
		if errorValue := os.WriteFile(actionToolsGoldenPath, rendered, 0o644); errorValue != nil {
			t.Fatal(errorValue)
		}
	}
	recorded, errorValue := os.ReadFile(actionToolsGoldenPath)
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	if !bytes.Equal(rendered, recorded) {
		t.Fatalf("the action tools a model is sent changed; compare %s with the builder, and pass -update-action-tools only when the change is intended", actionToolsGoldenPath)
	}
}
