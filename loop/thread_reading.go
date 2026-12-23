package loop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/taskstate"
)

var errThePersonWrote = errors.New("the person wrote in the thread")

const (
	threadMessageGuidance = "The person wrote this in the thread while you worked, and it is part of what you are doing now. It may correct the work, add to it, ask about it, call it off, or ask for something else instead. Decide what it means, update the plan, and let your final reply answer everything they wrote."
	unsentReplyGuidance   = "This reply was not sent, because the person wrote again before it went out. Read what they wrote, then reply to all of it:"
)

type threadMessage struct {
	MessageID   string `json:"messageID"`
	Instruction string `json:"instruction"`
	Reason      string `json:"reason,omitempty"`
	eventID     string
}

type threadReader struct {
	runner       *AgentTurnRunner
	taskRunID    string
	readEventIDs map[string]bool
}

func (agentTurnRunner *AgentTurnRunner) readerOfThread(taskRunID string) threadReader {
	return threadReader{
		runner:       agentTurnRunner,
		taskRunID:    taskRunID,
		readEventIDs: appliedSteerEventIDsFromTaskEvents(agentTurnRunner.taskRunService.ListTaskEvent(taskRunID)),
	}
}

func (reader threadReader) messages(isWanted func(eventID string) bool) []threadMessage {
	messages := []threadMessage{}
	for _, taskEvent := range reader.runner.taskRunService.ListTaskEvent(reader.taskRunID) {
		if taskEvent.Name != agentcontract.TaskEventAgentSteerReceived || !isWanted(taskEvent.TaskEventID) {
			continue
		}
		message := threadMessage{eventID: taskEvent.TaskEventID}
		if json.Unmarshal([]byte(taskEvent.Body), &message) == nil && strings.TrimSpace(message.Instruction) != "" {
			messages = append(messages, message)
		}
	}
	return messages
}

func (reader threadReader) unread() []threadMessage {
	return reader.messages(func(eventID string) bool { return !reader.readEventIDs[eventID] })
}

func (reader threadReader) withMessagesAlreadyRead(request AgentTurnRequest) AgentTurnRequest {
	for _, message := range reader.messages(func(eventID string) bool { return reader.readEventIDs[eventID] }) {
		request = message.addedTo(request)
	}
	return request
}

func (reader threadReader) readInto(state *agentTaskState, request AgentTurnRequest) (AgentTurnRequest, bool) {
	unread := reader.unread()
	for _, message := range unread {
		observation := newContentObservation(nextObservationIDForObservations(state.Observations), "steer", "", threadMessageGuidance+"\n"+marshalEventBody(map[string]string{
			"message":   strings.TrimSpace(message.Instruction),
			"reason":    strings.TrimSpace(message.Reason),
			"messageID": strings.TrimSpace(message.MessageID),
		}))
		observation.Summary = "The person wrote: " + strings.TrimSpace(message.Instruction)
		state.Observations = append(state.Observations, observation)
		state.Request = message.addedTo(state.Request)
		request = message.addedTo(request)
		reader.readEventIDs[message.eventID] = true
		reader.runner.appendEvent(reader.taskRunID, agentcontract.TaskEventTaskSteerApplied, marshalEventBody(map[string]string{
			"sourceEventID": message.eventID,
			"observationID": observation.ObservationID,
			"messageID":     strings.TrimSpace(message.MessageID),
		}))
	}
	return request, len(unread) > 0
}

func (reader threadReader) interruptedByAMessage(ctx context.Context) (context.Context, func()) {
	thinkingContext, interrupt := context.WithCancelCause(ctx)
	stopListening := reader.runner.taskRunService.RegisterTaskRunObserver(reader.taskRunID, func(turnEvent taskstate.RawTurnEvent) {
		if turnEvent.Name == agentcontract.TaskEventAgentSteerReceived {
			interrupt(errThePersonWrote)
		}
	})
	return thinkingContext, func() {
		stopListening()
		interrupt(nil)
	}
}

func (message threadMessage) addedTo(request AgentTurnRequest) AgentTurnRequest {
	request.MessagesSince = append(append([]string{}, request.MessagesSince...), message.Instruction)
	return request
}

func unsentReplyObservation(observations []turnObservation, reply string) turnObservation {
	return newContentObservation(nextObservationIDForObservations(observations), "unsent_reply", "", unsentReplyGuidance+"\n"+reply)
}
