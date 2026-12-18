package loop

import (
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func normalizePersistedActiveGoal(activeGoal ActiveGoal) ActiveGoal {
	activeGoal.SelectedToolNames = normalizePersistedToolNames(activeGoal.SelectedToolNames)
	activeGoal.OutcomeContract = normalizePersistedOutcomeContract(activeGoal.OutcomeContract)
	return activeGoal
}

func normalizePersistedOutcomeContract(contract OutcomeContract) OutcomeContract {
	contract.ExpectedResults = normalizePersistedExpectedResults(contract.ExpectedResults)
	return normalizeOutcomeContract(contract)
}

func normalizePersistedToolNames(toolNames []string) []string {
	normalizedToolNames := make([]string, 0, len(toolNames))
	for _, toolName := range toolNames {
		normalizedToolNames = appendUniqueStrings(normalizedToolNames, normalizePersistedToolName(toolName))
	}
	return normalizedToolNames
}

func normalizePersistedToolName(toolName string) string {
	switch strings.TrimSpace(toolName) {
	case "ask_choice":
		return toolcontract.AskInputToolName
	case "artifact.deliver", "file.attach":
		return toolcontract.FileDeliverToolName
	case "terminal.session":
		return toolcontract.BashToolName
	default:
		return toolcontract.CanonicalToolName(toolName)
	}
}

func normalizePersistedExpectedResults(results []ExpectedResult) []ExpectedResult {
	normalizedResults := make([]ExpectedResult, 0, len(results))
	for _, result := range results {
		result.AcceptanceHints = normalizePersistedToolNames(result.AcceptanceHints)
		normalizedResults = append(normalizedResults, result)
	}
	return normalizedResults
}

func normalizeOutcomeContract(contract OutcomeContract) OutcomeContract {
	contract.RequiredAttachmentSuffixes = appendUniqueStrings(contract.RequiredAttachmentSuffixes)
	contract.ExpectedResults = normalizeExpectedResults(contract.ExpectedResults)
	contract.ArtifactRequirement = normalizeArtifactRequirement(contract.ArtifactRequirement)
	if expectedResultRequiresFileAttachment(contract) {
		contract.ArtifactRequirement = ArtifactRequirementRequired
	}
	contract.Source = strings.TrimSpace(contract.Source)
	return contract
}

func normalizeArtifactRequirement(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case ArtifactRequirementRequired:
		return ArtifactRequirementRequired
	case ArtifactRequirementPreferred:
		return ArtifactRequirementPreferred
	case ArtifactRequirementNone, "":
		return ArtifactRequirementNone
	default:
		return ArtifactRequirementNone
	}
}
