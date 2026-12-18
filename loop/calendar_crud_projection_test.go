package loop

import (
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestCalendarFullCrudIsBackedByObservedFacts(t *testing.T) {
	addDescriptor, addObservation := calendarEffectObservation("calendar_add", "scheduled")
	updateDescriptor, updateObservation := calendarEffectObservation("calendar_update", "updated")
	deleteDescriptor, deleteObservation := calendarEffectObservation("calendar_delete", "deleted")
	projection := buildObservedResultProjection(
		AgentTurnRequest{ToolSet: newTestToolSetWithDefinitions([]toolcontract.ToolDefinition{addDescriptor, updateDescriptor, deleteDescriptor})},
		[]turnObservation{addObservation, updateObservation, deleteObservation},
	)
	for _, effect := range []string{"scheduled", "updated", "deleted"} {
		if !projectionHasObservedFact(projection.ObservedFacts, "calendar_event", effect) {
			t.Fatalf("expected calendar %s fact, got %+v", effect, projection.ObservedFacts)
		}
	}
}

func calendarEffectObservation(toolName string, effect string) (toolcontract.ToolDefinition, turnObservation) {
	return canonicalEffectObservation(
		toolName,
		`{"eventID":"tool-a"}`,
		[]toolcontract.ResourceEffect{{ObjectType: "calendar_event", Effect: effect, ID: "tool-a"}},
		[]toolcontract.ResourceEffectContract{{ObjectType: "calendar_event", Effect: effect, ResultField: "eventID", EffectIdentity: "id"}},
	)
}
