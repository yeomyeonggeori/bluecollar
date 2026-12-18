package loop

import (
	"testing"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestNormalizePersistedActiveGoalMigratesLegacyToolNames(t *testing.T) {
	activeGoal := ActiveGoal{
		SelectedToolNames: []string{"terminal.session", "file.attach"},
		OutcomeContract: OutcomeContract{
			ExpectedResults: []ExpectedResult{{
				Description:     "choice",
				Required:        true,
				AcceptanceHints: []string{"ask_choice"},
			}},
		},
	}

	normalizedGoal := normalizePersistedActiveGoal(activeGoal)

	assertSameStrings(t, normalizedGoal.SelectedToolNames, []string{toolcontract.BashToolName, toolcontract.FileDeliverToolName})
	assertSameStrings(t, normalizedGoal.OutcomeContract.ExpectedResults[0].AcceptanceHints, []string{toolcontract.AskInputToolName})
}

func TestNormalizePersistedActiveGoalCanonicalizesRenamedKernelTools(t *testing.T) {
	legacyToolNames := []string{"shell", "file_write", "file_edit", "find_tools"}
	activeGoal := ActiveGoal{
		SelectedToolNames: append([]string{}, legacyToolNames...),
	}

	normalizedGoal := normalizePersistedActiveGoal(activeGoal)

	canonicalToolNames := []string{
		toolcontract.BashToolName,
		toolcontract.WriteToolName,
		toolcontract.EditToolName,
		toolcontract.EquipToolName,
	}
	assertSameStrings(t, normalizedGoal.SelectedToolNames, canonicalToolNames)
}

func TestNormalizePersistedActiveGoalDoesNotMutateSource(t *testing.T) {
	activeGoal := ActiveGoal{
		SelectedToolNames: []string{"file.attach"},
		OutcomeContract: OutcomeContract{
			ExpectedResults: []ExpectedResult{{
				Description:     "delivered file",
				Required:        true,
				AcceptanceHints: []string{"artifact.deliver"},
			}},
		},
	}

	normalizePersistedActiveGoal(activeGoal)

	assertSameStrings(t, activeGoal.SelectedToolNames, []string{"file.attach"})
	assertSameStrings(t, activeGoal.OutcomeContract.ExpectedResults[0].AcceptanceHints, []string{"artifact.deliver"})
}

func TestNormalizeOutcomeContractRequiresArtifactForRequiredFileResult(t *testing.T) {
	contract := normalizeOutcomeContract(OutcomeContract{
		ExpectedResults: []ExpectedResult{{
			Type:        ExpectedResultTypeFile,
			Description: "attached report",
			Required:    true,
		}},
	})

	if contract.ArtifactRequirement != ArtifactRequirementRequired {
		t.Fatalf("expected required artifact, got %q", contract.ArtifactRequirement)
	}
}

func TestNormalizePersistedActiveGoalRestoresRequiredArtifactInvariant(t *testing.T) {
	activeGoal := normalizePersistedActiveGoal(ActiveGoal{OutcomeContract: OutcomeContract{
		ExpectedResults: []ExpectedResult{{
			Type:        ExpectedResultTypeFile,
			Description: "attached report",
			Required:    true,
		}},
	}})

	if activeGoal.OutcomeContract.ArtifactRequirement != ArtifactRequirementRequired {
		t.Fatalf("expected persisted required artifact, got %q", activeGoal.OutcomeContract.ArtifactRequirement)
	}
}

func TestNormalizeOutcomeContractDoesNotRequireArtifactForMessageResult(t *testing.T) {
	contract := normalizeOutcomeContract(OutcomeContract{ExpectedResults: []ExpectedResult{{
		Type:        ExpectedResultTypeMessage,
		Description: "final reply",
		Required:    true,
	}}})

	if contract.ArtifactRequirement != ArtifactRequirementNone {
		t.Fatalf("expected no artifact requirement, got %q", contract.ArtifactRequirement)
	}
}

func assertSameStrings(t *testing.T, actual []string, expected []string) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Fatalf("expected %+v, got %+v", expected, actual)
	}
	for index := range expected {
		if actual[index] != expected[index] {
			t.Fatalf("expected %+v, got %+v", expected, actual)
		}
	}
}
