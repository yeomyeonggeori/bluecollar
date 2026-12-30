package loop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestObservedURLInReplyIgnoresUncontractedOutput(t *testing.T) {
	toolSet := newTestToolSet([]string{"external.publish"})
	observations := []turnObservation{{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001"},
		Tool:           "external.publish",
		Output: toolcontract.ToolOutput{
			Content: `{"publicURL":"https://portfolio.example"}`,
			Data:    json.RawMessage(`{}`),
		},
	}}

	if links := linksMissingFromReply(toolSet, observations, "Published it."); len(links) > 0 {
		t.Fatalf("uncontracted URL must not be added to the reply: %q", links)
	}
}

func TestObservedURLInReplyUsesValidatedEffects(t *testing.T) {
	toolSet, observation := canonicalLinkObservation("external.publish", "https://portfolio.example")

	if links := linksMissingFromReply(toolSet, []turnObservation{observation}, "Published it."); !slices.Equal(links, []string{"https://portfolio.example"}) {
		t.Fatalf("expected the exact canonical URL, got %q", links)
	}

	observation.Effects[0].URL = "https://different.example"
	if links := linksMissingFromReply(toolSet, []turnObservation{observation}, "Published it."); len(links) > 0 {
		t.Fatalf("mismatched effect identity must not be added: %q", links)
	}
}

func TestObservedURLInReplyIgnoresWhatALookupFound(t *testing.T) {
	descriptor := canonicalLinkToolDefinition("web_search")
	descriptor.SideEffectClass = toolcontract.ToolSideEffectRead
	result := canonicalLinkToolResult("https://reference.example")
	toolSet := newTestToolSetWithDefinitions([]toolcontract.ToolDefinition{descriptor})
	observation := turnObservation{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001", Effects: result.Effects}, Tool: "web_search", Output: result.Output}

	if links := linksMissingFromReply(toolSet, []turnObservation{observation}, "Here is what I found."); len(links) > 0 {
		t.Fatalf("a URL a lookup found is not one the reply must carry: %q", links)
	}
}

func TestCompletionFactsNameTheExactURLAReplyLeavesOut(t *testing.T) {
	toolSet, observation := canonicalLinkObservation("document_share", "https://portfolio.example")
	request := AgentTurnRequest{ToolSet: toolSet}

	wrongURL := validateCompletionFacts(request, []turnObservation{observation}, nil, satisfiedFinishDocument("Shared it: https://different.example"))
	if !wrongURL.IsSatisfied || !slices.Equal(wrongURL.MissingLinks, []string{"https://portfolio.example"}) {
		t.Fatalf("a link left out is a gap in the words, which the rewrite fills without sending the work back, got %+v", wrongURL)
	}

	exactURL := validateCompletionFacts(request, []turnObservation{observation}, nil, satisfiedFinishDocument("Shared it: https://portfolio.example/"))
	if !exactURL.IsSatisfied || len(exactURL.MissingLinks) > 0 {
		t.Fatalf("expected normalized exact URL to pass, got %+v", exactURL)
	}
}

func canonicalLinkObservation(toolName string, publicURL string) (*toolcontract.ToolSet, turnObservation) {
	descriptor := canonicalLinkToolDefinition(toolName)
	result := canonicalLinkToolResult(publicURL)
	return newTestToolSetWithDefinitions([]toolcontract.ToolDefinition{descriptor}), turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001", Effects: result.Effects},
		Tool:           toolName,
		Output:         result.Output,
	}
}

func canonicalLinkToolDefinition(toolName string) toolcontract.ToolDefinition {
	descriptor := testToolDescriptor(toolName)
	descriptor.OutputSchema = json.RawMessage(`{"type":"object","properties":{"publicURL":{"type":"string"}},"required":["publicURL"],"additionalProperties":false}`)
	descriptor.ResultContract = &toolcontract.ToolResultContract{
		Schema: json.RawMessage(`{"type":"object","properties":{"publicURL":{"type":"string"}},"required":["publicURL"],"additionalProperties":false}`),
		Effects: []toolcontract.ResourceEffectContract{{
			ObjectType:     "document",
			Effect:         "published",
			ResultField:    "publicURL",
			EffectIdentity: "url",
		}},
	}
	return descriptor
}

func canonicalLinkToolResult(publicURL string) toolcontract.ToolResult {
	outputData := json.RawMessage(marshalEventBody(map[string]string{"publicURL": publicURL}))
	return toolcontract.ToolResult{
		Output:  toolcontract.ToolOutput{Content: string(outputData), Data: outputData},
		Effects: []toolcontract.ResourceEffect{{ObjectType: "document", Effect: "published", URL: publicURL}},
	}
}
