package loop

import "context"

const decidedSkillReason = "decision_model"

func (agentKernel *AgentKernel) AvailableSkills() []SkillInstruction {
	return append([]SkillInstruction{}, agentKernel.currentInstructionBundle().Skills...)
}

func (agentKernel *AgentKernel) selectSkillsForTheTurn(ctx context.Context, baseInstructionBundle InstructionBundle, request AgentRequest, intakeDecision IntakeDecision) InstructionBundle {
	skillSearchQueryRouter := NewSkillSearchQueryRouter(agentKernel.classificationLanguageModel())
	if !intakeDecision.HasDecidedSkills {
		return selectInstructionBundleForRequestWithRetrieverAndRouter(ctx, baseInstructionBundle, request, agentKernel.skillRetriever, skillSearchQueryRouter)
	}
	return selectInstructionBundleFromRetrieval(ctx, baseInstructionBundle, request, decidedSkillRetrieval(intakeDecision.InitialSkillNames), skillSearchQueryRouter)
}

func decidedSkillRetrieval(skillNames []string) SkillRetrievalResult {
	candidates := make([]SkillCandidate, 0, len(skillNames))
	for _, skillName := range skillNames {
		candidates = append(candidates, SkillCandidate{Name: skillName, Score: 1, Reason: decidedSkillReason})
	}
	return SkillRetrievalResult{RetrievalMode: decidedSkillReason, CandidateCount: len(candidates), SelectedCandidates: candidates}
}
