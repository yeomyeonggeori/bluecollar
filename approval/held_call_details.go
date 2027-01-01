package approval

import (
	"encoding/json"
	"html"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/holdrecord"
)

const (
	resolvedTargetDetail         = "resolvedTarget"
	resolvedTargetAddressDetail  = "resolvedTargetAddress"
	resolvedTargetStartsAtDetail = "resolvedTargetStartsAt"
	targetPreviewDetail          = "targetPreview"
	targetFactsDetail            = "targetFacts"
)

var targetDetailNames = []string{resolvedTargetDetail, resolvedTargetAddressDetail, resolvedTargetStartsAtDetail, targetPreviewDetail, targetFactsDetail}

func quotedDetail(facts holdrecord.QuestionFacts) (string, string) {
	if isHandoff(facts) {
		return "", ""
	}
	if preview := resolvedPreview(facts); preview != "" {
		return targetPreviewDetail, preview
	}
	name := strings.TrimSpace(facts.Tool.ApprovalQuotedField)
	if text := strings.TrimSpace(inputText(facts, name)); text != "" {
		return name, text
	}
	return "", ""
}

func resolvedPreview(facts holdrecord.QuestionFacts) string {
	if !facts.Target.IsResolved() {
		return ""
	}
	return strings.TrimSpace(facts.Target.Preview)
}

func inputText(facts holdrecord.QuestionFacts, name string) string {
	document := map[string]json.RawMessage{}
	if json.Unmarshal(facts.Input, &document) != nil {
		return ""
	}
	return detailText(document[name])
}

func quotation(facts holdrecord.QuestionFacts) string {
	_, text := quotedDetail(facts)
	if text == "" {
		return ""
	}
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, "> "+line)
	}
	return strings.Join(lines, "\n")
}

func foldableDetail(facts holdrecord.QuestionFacts) string {
	if isHandoff(facts) || !facts.Target.IsResolved() {
		return ""
	}
	return strings.TrimSpace(facts.Target.Detail)
}

func foldedDetail(facts holdrecord.QuestionFacts, label string) string {
	detail := foldableDetail(facts)
	if detail == "" {
		return ""
	}
	fence := fenceLongerThanAnyIn(detail)
	return foldOpening(label) + "\n\n" + fence + "\n" + detail + "\n" + fence + "\n\n</details>"
}

func foldOpening(label string) string {
	if label == "" {
		return "<details>"
	}
	return "<details>\n<summary>" + html.EscapeString(label) + "</summary>"
}

func fenceLongerThanAnyIn(text string) string {
	longestRun, run := 0, 0
	for _, character := range text {
		if character != '`' {
			run = 0
			continue
		}
		run++
		longestRun = max(longestRun, run)
	}
	return strings.Repeat("`", max(3, longestRun+1))
}

func detailsForTheQuestion(facts holdrecord.QuestionFacts) map[string]json.RawMessage {
	details := actionDetails(facts)
	delete(details, quotedNameOf(facts))
	if startsAt, isPresent := details[resolvedTargetStartsAtDetail]; isPresent {
		addDetail(details, resolvedTargetStartsAtDetail, momentForPerson(detailText(startsAt), facts.ResponseLanguage, facts.RequesterTimeZone))
	}
	if len(details) == 0 {
		return nil
	}
	return details
}

func rawCallDetails(facts holdrecord.QuestionFacts) string {
	if isHandoff(facts) {
		return ""
	}
	details := actionDetails(facts)
	lines := []string{}
	for _, name := range rawDetailNamesInShowingOrder(details) {
		lines = append(lines, detailLines(name, detailText(details[name]))...)
	}
	return strings.Join(lines, "\n")
}

func rawDetailNamesInShowingOrder(details map[string]json.RawMessage) []string {
	names := []string{}
	for _, name := range targetDetailNames {
		if _, isPresent := details[name]; isPresent {
			names = append(names, name)
		}
	}
	inputNames := []string{}
	for name := range details {
		if !slices.Contains(targetDetailNames, name) {
			inputNames = append(inputNames, name)
		}
	}
	slices.Sort(inputNames)
	return append(names, inputNames...)
}

func detailLines(label string, text string) []string {
	if !strings.Contains(text, "\n") {
		return []string{label + ": " + text}
	}
	lines := []string{label + ":"}
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, "> "+line)
	}
	return lines
}

func detailText(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	var texts []string
	if json.Unmarshal(value, &texts) == nil {
		return strings.Join(texts, ", ")
	}
	return strings.TrimSpace(string(value))
}
