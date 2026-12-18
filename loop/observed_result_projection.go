package loop

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type ObservedFact struct {
	ObjectType    string `json:"objectType"`
	Effect        string `json:"effect"`
	ObservationID string `json:"observationID,omitempty"`
	ToolName      string `json:"toolName,omitempty"`
	ID            string `json:"id,omitempty"`
	Path          string `json:"path,omitempty"`
	URL           string `json:"url,omitempty"`
}

type ProjectionRecoverableAction struct {
	ToolName string `json:"toolName"`
	Reason   string `json:"reason"`
}

type ObservedResultProjection struct {
	ObservedFacts      []ObservedFact                `json:"observedFacts,omitempty"`
	RecoverableActions []ProjectionRecoverableAction `json:"recoverableActions,omitempty"`
}

func buildObservedResultProjection(request AgentTurnRequest, observations []turnObservation) ObservedResultProjection {
	facts := observedFactsFromObservations(request.ToolSet, observations)
	facts = deduplicateObservedFacts(facts)
	return ObservedResultProjection{
		ObservedFacts:      facts,
		RecoverableActions: recoverableActionsForProjection(observations),
	}
}

func observedFactsFromObservations(toolSet *toolcontract.ToolSet, observations []turnObservation) []ObservedFact {
	facts := []ObservedFact{}
	for _, observation := range observations {
		if observation.Failed() {
			continue
		}
		facts = append(facts, factsFromObservation(toolSet, observation)...)
	}
	return facts
}

func factsFromObservation(toolSet *toolcontract.ToolSet, observation turnObservation) []ObservedFact {
	if toolSet == nil || len(observation.Effects) == 0 {
		return nil
	}
	descriptor, isRegistered := toolSet.ToolDefinition(observation.Tool)
	if !isRegistered || descriptor.ResultContract == nil {
		return nil
	}
	result := toolcontract.ToolResult{Output: observation.Output, Effects: observation.Effects}
	if toolcontract.ValidateSuccessfulToolResult(*descriptor.ResultContract, result) != nil {
		return nil
	}
	return observedFactsFromResourceEffects(observation)
}

func observedFactsFromResourceEffects(observation turnObservation) []ObservedFact {
	facts := make([]ObservedFact, 0, len(observation.Effects))
	for _, resourceEffect := range observation.Effects {
		facts = append(facts, ObservedFact{
			ObjectType:    strings.TrimSpace(resourceEffect.ObjectType),
			Effect:        strings.TrimSpace(resourceEffect.Effect),
			ObservationID: observation.ObservationID,
			ToolName:      observation.Tool,
			ID:            strings.TrimSpace(resourceEffect.ID),
			Path:          strings.TrimSpace(resourceEffect.Path),
			URL:           strings.TrimSpace(resourceEffect.URL),
		})
	}
	return facts
}

func recoverableActionsForProjection(observations []turnObservation) []ProjectionRecoverableAction {
	actions := []ProjectionRecoverableAction{}
	for _, observation := range observations {
		if !observation.Failed() || strings.TrimSpace(observation.Tool) == "" {
			continue
		}
		if observation.RecoveryPacket == nil && !observation.SafeRetry() {
			continue
		}
		actions = append(actions, ProjectionRecoverableAction{
			ToolName: observation.Tool,
			Reason:   firstNonEmptyString(observation.FailureSummary(), observation.ContentText()),
		})
	}
	return actions
}

func deduplicateObservedFacts(facts []ObservedFact) []ObservedFact {
	seenFacts := map[string]bool{}
	deduplicatedFacts := []ObservedFact{}
	for _, fact := range facts {
		key := strings.Join([]string{fact.ObjectType, fact.Effect, fact.ObservationID, fact.ToolName, fact.ID, fact.Path, fact.URL}, "\x00")
		if seenFacts[key] {
			continue
		}
		seenFacts[key] = true
		deduplicatedFacts = append(deduplicatedFacts, fact)
	}
	return deduplicatedFacts
}
