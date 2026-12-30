package loop

import (
	"regexp"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

var observedURLPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

func linksMissingFromReply(toolSet *toolcontract.ToolSet, observations []turnObservation, reply string) []string {
	observedURLs := observedFactURLs(observedFactsFromObservations(toolSet, changingObservations(toolSet, observations)))
	if finishMessageContainsObservedURL(reply, observedURLs) {
		return nil
	}
	return observedURLs
}

func observedFactURLs(facts []ObservedFact) []string {
	urls := []string{}
	for _, fact := range facts {
		if normalizedURL := normalizeObservedURL(fact.URL); normalizedURL != "" {
			urls = appendUniqueStrings(urls, normalizedURL)
		}
	}
	return urls
}

func finishMessageContainsObservedURL(finishMessage string, observedURLs []string) bool {
	messageURLs := observedURLsFromText(finishMessage)
	for _, observedURL := range observedURLs {
		if stringSliceContains(messageURLs, normalizeObservedURL(observedURL)) {
			return true
		}
	}
	return false
}

func observedURLsFromText(value string) []string {
	urls := []string{}
	for _, match := range observedURLPattern.FindAllString(value, -1) {
		urls = appendUniqueStrings(urls, normalizeObservedURL(match))
	}
	return urls
}

func normalizeObservedURL(value string) string {
	normalizedURL := strings.TrimRight(strings.TrimSpace(value), ".,);:!?")
	return strings.TrimRight(normalizedURL, "/")
}

func changingObservations(toolSet *toolcontract.ToolSet, observations []turnObservation) []turnObservation {
	changing := []turnObservation{}
	for _, observation := range observations {
		definition, isFound := toolSet.ToolDefinition(observation.Tool)
		if isFound && toolcontract.ToolDefinitionSideEffectClass(definition) == toolcontract.ToolSideEffectRead {
			continue
		}
		changing = append(changing, observation)
	}
	return changing
}
