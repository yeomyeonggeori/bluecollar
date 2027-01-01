package loop

import (
	"context"
	"encoding/json"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const equippedSkillReason = "equip"

func (agentTurnRunner *AgentTurnRunner) readEquippedSkills(ctx context.Context, taskRunID string, state *agentTaskState, observation turnObservation) {
	if readingObservation, isNew := state.readEquippedSkills(ctx, []turnObservation{observation}); isNew {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentSkillsRead, marshalEventBody(readingObservation))
	}
}

func (state *agentTaskState) readEquippedSkills(ctx context.Context, observations []turnObservation) (turnObservation, bool) {
	unreadSkillNames := toolNamesExcept(equippedSkillNames(observations), selectedSkillNameList(state.Request.SkillDecisions))
	reading := readSkillsWithin(ctx, toolResultContextLimit, skillInstructionsNamed(state.Request.AvailableSkills, unreadSkillNames))
	prompt := reading.prompt()
	if prompt == "" {
		return turnObservation{}, false
	}
	state.Request.SkillDecisions = append(state.Request.SkillDecisions, reading.decisions(normalizedAgentProfileName(state.Request.ProfileName), equippedSkillReason)...)
	readingObservation := newContentObservation(nextObservationIDForObservations(state.Observations), "policy", "", prompt)
	state.Observations = append(state.Observations, readingObservation)
	return readingObservation, true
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
