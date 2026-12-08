package loop

import (
	"encoding/json"
	"strings"
)

func progressReplyAllowed(message string, observations []turnObservation) bool {
	if _, isRepeat := replyDeliveredWithTheSameWords(message, observations); isRepeat {
		return false
	}
	return deliveredReplyCount(observations) < 3
}

func replyDeliveredWithTheSameWords(message string, observations []turnObservation) (string, bool) {
	normalizedMessage := normalizeProgressMessage(message)
	for _, observation := range observations {
		sentMessage, wasSent := deliveredReplyMessage(observation)
		if wasSent && normalizeProgressMessage(sentMessage) == normalizedMessage {
			return observation.ObservationID, true
		}
	}
	return "", false
}

func deliveredReplyCount(observations []turnObservation) int {
	count := 0
	for _, observation := range observations {
		if _, wasSent := deliveredReplyMessage(observation); wasSent {
			count++
		}
	}
	return count
}

func normalizeProgressMessage(message string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(message))), " ")
}

func toolObservationMessage(observation turnObservation) string {
	var document struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(observation.StructuredOutput(), &document) != nil {
		return ""
	}
	return strings.TrimSpace(document.Message)
}

func finishActionMessage(actionDocument turnActionDocument) string {
	return strings.TrimSpace(actionDocument.Message)
}

func approvalObservationUserFacingMessage(observation turnObservation) string {
	var document struct {
		UserFacingMessage string `json:"userFacingMessage"`
		Message           string `json:"message"`
		Question          string `json:"question"`
	}
	if json.Unmarshal(observation.StructuredOutput(), &document) != nil {
		return ""
	}
	return firstNonEmptyString(document.UserFacingMessage, document.Message, document.Question)
}
