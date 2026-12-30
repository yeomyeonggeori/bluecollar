package loop

import (
	"encoding/json"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

// The schemas a turn starts with go ahead of the person's message, where they are read from
// cache. The state message, which is sent in full on every call, says only what changed since.
type listedTools struct {
	starting string
	changes  string
}

func listedToolsFor(state agentTaskState) listedTools {
	callable := agentActionMenu(state).toolDefinitions
	starting := startingToolDefinitions(state)
	return listedTools{
		starting: toolsCalledThroughCallText(starting),
		changes: strings.Join(nonEmptyStrings([]string{
			addedToolsText(toolDefinitionsNotIn(callable, starting)),
			withdrawnToolsText(toolDefinitionNames(toolDefinitionsNotIn(starting, callable))),
		}), "\n\n"),
	}
}

func startingToolDefinitions(state agentTaskState) []toolcontract.ToolDefinition {
	toolSet := state.Request.ToolSet
	if state.StartingToolNames != nil {
		toolSet = toolSet.WithAllowedToolNames(exposedToolIDsForFiltering(state.StartingToolNames))
	}
	return actionMenu{}.offering(toolSet).toolDefinitions
}

func toolDefinitionsNotIn(definitions []toolcontract.ToolDefinition, excluded []toolcontract.ToolDefinition) []toolcontract.ToolDefinition {
	excludedNames := toolDefinitionNames(excluded)
	remaining := []toolcontract.ToolDefinition{}
	for _, definition := range definitions {
		if !stringSliceContains(excludedNames, definition.Name) {
			remaining = append(remaining, definition)
		}
	}
	return remaining
}

func addedToolsText(added []toolcontract.ToolDefinition) string {
	if len(added) == 0 {
		return ""
	}
	return "Added to the tools listed ahead of the task. " + toolsCalledThroughCallText(added)
}

func withdrawnToolsText(withdrawnNames []string) string {
	if len(withdrawnNames) == 0 {
		return ""
	}
	return "Listed ahead of the task but not callable now: " + strings.Join(withdrawnNames, ", ") + "."
}

func listedToolNames(toolSet *toolcontract.ToolSet) []string {
	return toolDefinitionNames(actionMenu{}.offering(toolSet).toolDefinitions)
}

func startingToolNamesFromTaskEvents(events []agentcontract.TaskEvent) []string {
	for index := len(events) - 1; index >= 0; index-- {
		if events[index].Name != agentcontract.TaskEventAgentStepWorkingSet {
			continue
		}
		var workingSet struct {
			StartingToolNames []string `json:"startingToolNames"`
		}
		_ = json.Unmarshal([]byte(events[index].Body), &workingSet)
		return workingSet.StartingToolNames
	}
	return nil
}
