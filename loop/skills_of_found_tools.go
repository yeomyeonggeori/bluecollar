package loop

import "github.com/yeomyeonggeori/blueprotocol/agentcontract"

func (agentTurnRunner *AgentTurnRunner) readSkillsOfFoundTools(taskRunID string, state *agentTaskState) {
	if reading, isNew := state.readSkillsOfFoundTools(); isNew {
		agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentSkillsRead, marshalEventBody(reading))
	}
}

func (state *agentTaskState) readSkillsOfFoundTools() (turnObservation, bool) {
	amendedDecisions := withOwningSkillDecisions(state.Request.SkillDecisions, state.Request.AvailableSkills, foundToolNamesFromObservations(state.Observations))
	newSkillNames := []string{}
	for _, decision := range amendedDecisions[len(state.Request.SkillDecisions):] {
		newSkillNames = append(newSkillNames, decision.Name)
	}
	state.Request.SkillDecisions = amendedDecisions
	prompt := buildSelectedSkillInstructionPrompt(skillInstructionsNamed(state.Request.AvailableSkills, newSkillNames))
	if prompt == "" {
		return turnObservation{}, false
	}
	reading := newContentObservation(nextObservationIDForObservations(state.Observations), "policy", "", prompt)
	state.Observations = append(state.Observations, reading)
	return reading, true
}
