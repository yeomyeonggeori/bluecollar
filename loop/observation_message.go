package loop

import (
	"encoding/json"
	"strings"
)

func progressReplyAllowed(message string, observations []turnObservation) bool {
	normalizedMessage := normalizeProgressMessage(message)
	count := 0
	for _, observation := range observations {
		sentMessage, wasSent := deliveredReplyMessage(observation)
		if !wasSent {
			continue
		}
		count++
		if normalizeProgressMessage(sentMessage) == normalizedMessage {
			return false
		}
	}
	return count < 3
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
