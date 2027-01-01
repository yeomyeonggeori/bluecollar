package loop

import (
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const equippedSkillReason = "equip"

func (agentTurnRunner *AgentTurnRunner) readEquippedSkills(taskRunID string, state *agentTaskState, observation turnObservation) {
	if reading, isNew := state.readEquippedSkills([]turnObservation{observation}); isNew {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentSkillsRead, marshalEventBody(reading))
	}
}

func (state *agentTaskState) readEquippedSkills(observations []turnObservation) (turnObservation, bool) {
	unreadSkillNames := toolNamesExcept(equippedSkillNames(observations), selectedSkillNameList(state.Request.SkillDecisions))
	readSkills, unreadSkills := skillsReadWithin(toolResultContextLimit, skillInstructionsNamed(state.Request.AvailableSkills, unreadSkillNames))
	prompt := strings.Join(nonEmptyStrings([]string{buildSelectedSkillInstructionPrompt(readSkills), unreadSkillsPrompt(unreadSkills)}), "\n\n")
	if prompt == "" {
		return turnObservation{}, false
	}
	for _, skillInstruction := range readSkills {
		state.Request.SkillDecisions = append(state.Request.SkillDecisions, selectedSkillDecision(skillInstruction, normalizedAgentProfileName(state.Request.ProfileName), equippedSkillReason))
	}
	reading := newContentObservation(nextObservationIDForObservations(state.Observations), "policy", "", prompt)
	state.Observations = append(state.Observations, reading)
	return reading, true
}

func equippedToolNames(observations []turnObservation) []string {
	toolNames := []string{}
	for _, equipped := range equippedIn(observations) {
		for _, selectedTool := range equipped.SelectedTools {
			toolNames = appendUniqueStrings(toolNames, selectedTool.Name)
		}
	}
	return toolNames
}

func equippedSkillNames(observations []turnObservation) []string {
	skillNames := []string{}
	for _, equipped := range equippedIn(observations) {
		for _, selectedSkill := range equipped.SelectedSkills {
			skillNames = appendUniqueStrings(skillNames, selectedSkill.Name)
		}
	}
	return skillNames
}

func equippedIn(observations []turnObservation) []agentcontract.EquippedTools {
	equipped := []agentcontract.EquippedTools{}
	for _, observation := range observations {
		if observation.Action != "continue" || observation.Failed() || !toolexposure.ToolNamesMatch(observation.Tool, toolcontract.EquipToolName) {
			continue
		}
		var found agentcontract.EquippedTools
		if json.Unmarshal(observation.Output.Data, &found) == nil {
			equipped = append(equipped, found)
		}
	}
	return equipped
}
