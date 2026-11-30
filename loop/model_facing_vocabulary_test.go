package loop

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestThePromptNeverNamesARetiredAction(t *testing.T) {
	retiredWords := []string{"finish", "ask_input", "file_deliver", "plan_update", "request_tools"}
	for name, promptText := range modelFacingPromptStrings() {
		for _, retiredWord := range retiredWords {
			if strings.Contains(promptText, retiredWord) {
				t.Errorf("%s still names %q to the model, which can only reply and continue now", name, retiredWord)
			}
		}
	}
}

func TestThePromptNeverNamesTheMachineryThatAssemblesIt(t *testing.T) {
	runtimeWords := []string{"kernel", "tool budget", "exposure", "provider tool"}
	for name, promptText := range modelFacingPromptStrings() {
		for _, runtimeWord := range runtimeWords {
			if strings.Contains(strings.ToLower(promptText), runtimeWord) {
				t.Errorf("%s tells the model about %q, which is how the runtime builds what it sees rather than something it can act on", name, runtimeWord)
			}
		}
	}
}

func modelFacingPromptStrings() map[string]string {
	promptStrings := map[string]string{}
	for stateName, state := range promptStatesReachingTheModel() {
		request, _ := nativeAgentActionRequest(state)
		for _, tool := range request.Tools {
			promptStrings[stateName+" action tool "+tool.Function.Name] = tool.Function.Description + string(tool.Function.Parameters)
		}
		for index, message := range request.Messages {
			promptStrings[stateName+" message "+strconv.Itoa(index)] = message.Content
		}
	}
	return promptStrings
}

func kernelPromptStates() map[string]agentTaskState {
	kernelToolSet := newTestToolSet([]string{
		toolcontract.ReadToolName,
		toolcontract.WriteToolName,
		toolcontract.EditToolName,
		toolcontract.BashToolName,
		toolcontract.PlanToolName,
		toolcontract.EquipToolName,
	})
	request := AgentTurnRequest{
		Prompt:            "어제 회의록을 정리해서 파일로 보내줘",
		WorkspaceRootPath: "/workspace",
		ConversationID:    "conversation-1",
		RequesterIdentity: RequesterIdentity{
			RequesterName: "이샘플",
		},
		TaskLevel: TaskLevelMedium,
		ToolSet:   kernelToolSet,
		OutcomeContract: OutcomeContract{
			ArtifactRequirement: ArtifactRequirementRequired,
			ExpectedResults:     []ExpectedResult{{ID: "attached-file", Type: ExpectedResultTypeFile, Description: "정리된 회의록 파일", Required: true}},
		},
	}
	failedState := buildInitialAgentTaskState(request, TurnOptions{}, "task-run-1")
	failedState.Observations = []turnObservation{toolFailureObservation("obs-001", toolcontract.BashToolName, "command exited with status 1")}
	return map[string]agentTaskState{
		"kernel turn":                buildInitialAgentTaskState(request, TurnOptions{}, "task-run-1"),
		"kernel turn with a failure": failedState,
	}
}

func TestOnlyATurnWithSomebodyToAnswerIsToldItCanAsk(t *testing.T) {
	askingRequest := AgentTurnRequest{ToolSet: newTestToolSet([]string{toolcontract.BashToolName, toolcontract.AskInputToolName})}
	silentRequest := AgentTurnRequest{ToolSet: newTestToolSet([]string{toolcontract.BashToolName})}

	if !strings.Contains(systemInstructionFor(TurnOptions{}, askingRequest).Text(), "expectsAnswer=true") {
		t.Fatal("expected a turn that can ask to be told how")
	}
	if strings.Contains(systemInstructionFor(TurnOptions{}, silentRequest).Text(), "expectsAnswer") {
		t.Fatal("expected a turn with nobody to answer not to be offered a question it cannot ask")
	}
}

func TestAskingGuidanceKeepsIndependentWorkSeparateFromTheMissingChoice(t *testing.T) {
	request := AgentTurnRequest{ToolSet: newTestToolSet([]string{toolcontract.AskInputToolName})}
	instruction := systemInstructionFor(TurnOptions{}, request).Text()
	for _, requirement := range []string{
		"complete the independently requested work whose inputs and authorization are already clear",
		"Ask only for the remaining choice",
		"do not invent missing values or perform work that depends on that choice",
	} {
		if !strings.Contains(instruction, requirement) {
			t.Fatalf("asking guidance is missing %q", requirement)
		}
	}
}

func promptStatesReachingTheModel() map[string]agentTaskState {
	states := map[string]agentTaskState{}
	for stateName, state := range kernelPromptStates() {
		states[stateName] = state
	}
	for stateName, state := range promptBudgetFixtures() {
		states[stateName] = state
	}
	return states
}
