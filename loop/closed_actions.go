package loop

import "strings"

const (
	replyClosedReason = "reply is closed: the last final reply was refused and no tool call has succeeded since. Do the missing work with a tool call; that opens it again."
	failClosedReason  = "fail is closed: the runtime has recorded nothing that stops this task, and there is budget left to do it. Keep working, or send the reply."
	failOpenText      = "fail is open."
)

type closedActions map[string]string

// The tools sit ahead of every message, so an action is closed here and refused when it is
// called. Leaving it out of the tools would lose the cache of the whole conversation.
func closedActionsFor(state agentTaskState) closedActions {
	closed := closedActions{}
	if !shouldExposeFinishAction(state) {
		closed["reply"] = replyClosedReason
	}
	if !shouldExposeFailAction(state) && (closed["reply"] == "" || agentActionMenu(state).canCallTools) {
		closed["fail"] = failClosedReason
	}
	return closed
}

func (closed closedActions) stateText() string {
	lines := nonEmptyStrings([]string{closed["reply"]})
	if closed["fail"] == "" {
		lines = append(lines, failOpenText)
	}
	return strings.Join(lines, "\n")
}
