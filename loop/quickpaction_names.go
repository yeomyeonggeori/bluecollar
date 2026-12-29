package loop

import (
	"regexp"
	"sort"
	"strings"
)

const (
	quickpactionNamesMaximumCharacters = 400
	quickpactionNameMaximumCharacters  = 120
	quickpactionNameMinimumCharacters  = 5
	quickpactionNameOuterPunctuation   = "./:"
	personalNumberMinimumDigits        = 9
)

var (
	nameCandidatePattern   = regexp.MustCompile(`[A-Za-z0-9_./:-]{5,}`)
	distinctiveNamePattern = regexp.MustCompile(`[0-9/_.]|[a-z][A-Z]`)
	letterPattern          = regexp.MustCompile(`[A-Za-z]`)
	digitPattern           = regexp.MustCompile(`[0-9]`)
	numberPattern          = regexp.MustCompile(`[+]?[0-9][0-9 \t\x{00A0}+.()-]*[0-9]`)
	wordPattern            = regexp.MustCompile(`[A-Za-z0-9_./:@+()-]+`)
)

// A host hides phone and card numbers by their whole shape. A piece of one, cut at a space or
// a plus sign, would no longer be recognized, so no piece of a long number becomes a name.
func distinctiveNames(text string) []string {
	names := []string{}
	seen := map[string]bool{}
	numbers := longNumberSpans(text)
	for _, span := range nameCandidatePattern.FindAllStringIndex(text, -1) {
		candidate := text[span[0]:span[1]]
		for len(numbers) > 0 && numbers[0][1] <= span[0] {
			numbers = numbers[1:]
		}
		if len(numbers) > 0 && numbers[0][0] < span[1] {
			isWholeNumberInside := span[0] <= numbers[0][0] && lastOverlapping(numbers, span[1])[1] <= span[1]
			if !isWholeNumberInside || !letterPattern.MatchString(candidate) {
				continue
			}
		}
		name := strings.Trim(candidate, quickpactionNameOuterPunctuation)
		if len(name) < quickpactionNameMinimumCharacters || len(name) > quickpactionNameMaximumCharacters || seen[name] || !distinctiveNamePattern.MatchString(name) {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

func longNumberSpans(text string) [][]int {
	spans := [][]int{}
	for _, span := range numberPattern.FindAllStringIndex(text, -1) {
		if len(digitPattern.FindAllStringIndex(text[span[0]:span[1]], personalNumberMinimumDigits)) == personalNumberMinimumDigits {
			spans = append(spans, span)
		}
	}
	return spans
}

func lastOverlapping(spans [][]int, end int) []int {
	last := spans[0]
	for _, span := range spans {
		if span[0] >= end {
			break
		}
		last = span
	}
	return last
}

// textPrefix ends before a word or a long number rather than inside one, for the same reason.
func textPrefix(text string, maximumBytes int) string {
	if len(text) <= maximumBytes {
		return text
	}
	spans := append(wordPattern.FindAllStringIndex(text, -1), longNumberSpans(text)...)
	cut := maximumBytes
	for isMoved := true; isMoved; {
		isMoved = false
		for _, span := range spans {
			if span[0] < cut && cut < span[1] {
				cut = span[0]
				isMoved = true
			}
		}
	}
	return strings.ToValidUTF8(text[:cut], "")
}

// nameLedger counts where each path, identifier and number is still visible, so a removal
// can say which ones it would lose.
type nameLedger struct {
	mentions map[string]int
	visible  map[string]int
}

func newNameLedger(observations []turnObservation) nameLedger {
	ledger := nameLedger{mentions: map[string]int{}, visible: map[string]int{}}
	for _, observation := range observations {
		for _, text := range []string{observation.AssistantText, string(observation.ToolInput), observation.ContentText()} {
			for _, name := range distinctiveNames(text) {
				ledger.mentions[name]++
				ledger.visible[name]++
			}
		}
	}
	return ledger
}

// remove takes the text out and returns the names that would vanish with it, most mentioned first.
func (ledger nameLedger) remove(text string, stillShown string) []string {
	names := distinctiveNames(text)
	ledger.count(names, -1)
	ledger.count(distinctiveNames(stillShown), 1)
	vanishing := []string{}
	for _, name := range names {
		if ledger.visible[name] <= 0 {
			vanishing = append(vanishing, name)
		}
	}
	sort.SliceStable(vanishing, func(first int, second int) bool {
		return ledger.mentions[vanishing[first]] > ledger.mentions[vanishing[second]]
	})
	kept := []string{}
	characters := 0
	for _, name := range vanishing {
		if characters+len(name)+2 > quickpactionNamesMaximumCharacters {
			continue
		}
		characters += len(name) + 2
		kept = append(kept, name)
	}
	ledger.count(kept, 1)
	return kept
}

func (ledger nameLedger) count(names []string, change int) {
	for _, name := range names {
		ledger.visible[name] += change
	}
}
