package loop

import (
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func outstandingFailure() turnObservation {
	return turnObservation{
		ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-001", Failure: &toolcontract.ToolFailure{Kind: toolcontract.FailureExternalService, Code: "operation_failed"}},
		Action:         "continue",
		Tool:           "desktop_act",
		ToolInputKey:   "desktop_act\x00{}",
	}
}

func finishResolving(failureResolution string) turnActionDocument {
	finish := satisfiedFinishDocument("could not open the page")
	finish.FailureResolution = failureResolution
	return finish
}

func TestFinishWhileAFailureIsOutstandingMustSayHowItWasResolved(t *testing.T) {
	result := validateCompletionFacts(AgentTurnRequest{}, []turnObservation{outstandingFailure()}, nil, finishResolving(""))
	if result.IsSatisfied {
		t.Fatal("a satisfied finish with an outstanding failure and no failureResolution completed the task")
	}
}

func TestFinishWhileAFailureIsOutstandingCompletesWithAnAnswerThatNeedsNoTool(t *testing.T) {
	result := validateCompletionFacts(AgentTurnRequest{}, []turnObservation{outstandingFailure()}, nil, finishResolving(failureResolutionNoToolFallback))
	if !result.IsSatisfied {
		t.Fatalf("no_tool_fallback was refused: %s", result.Message)
	}
}

func TestARecoveryTheRecordDoesNotShowIsRefused(t *testing.T) {
	result := validateCompletionFacts(AgentTurnRequest{}, []turnObservation{outstandingFailure()}, nil, finishResolving(failureResolutionRecoveredWithSuccess))
	if result.IsSatisfied || !strings.Contains(result.Message, "obs-001") {
		t.Fatalf("recovered_with_success with nothing succeeding after the failure completed the task: %+v", result)
	}
}

func TestARecoveryTheRecordShowsCompletes(t *testing.T) {
	lookup := turnObservation{ToolCallResult: agentcontract.ToolCallResult{ObservationID: "obs-002"}, Action: "continue", Tool: "file_read", ToolIsReadOnly: true}
	result := validateCompletionFacts(AgentTurnRequest{}, []turnObservation{outstandingFailure(), lookup}, nil, finishResolving(failureResolutionRecoveredWithSuccess))
	if !result.IsSatisfied {
		t.Fatalf("recovered_with_success after a later call succeeded was refused: %s", result.Message)
	}
}

func TestFinishWithNoOutstandingFailureNeedsNoResolution(t *testing.T) {
	result := validateCompletionFacts(AgentTurnRequest{}, nil, nil, finishResolving(""))
	if !result.IsSatisfied {
		t.Fatalf("a finish with nothing failed was refused: %s", result.Message)
	}
}
