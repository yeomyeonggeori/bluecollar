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
	quickpactionNameOuterPunctuation   = "./:-"
)

var (
	nameCandidatePattern   = regexp.MustCompile(`[A-Za-z0-9_./:-]{5,}`)
	distinctiveNamePattern = regexp.MustCompile(`[0-9/_.]|[a-z][A-Z]`)
)

func distinctiveNames(text string) []string {
	names := []string{}
	seen := map[string]bool{}
	for _, candidate := range nameCandidatePattern.FindAllString(text, -1) {
		name := strings.Trim(candidate, quickpactionNameOuterPunctuation)
		if len(name) < quickpactionNameMinimumCharacters || len(name) > quickpactionNameMaximumCharacters || seen[name] || !distinctiveNamePattern.MatchString(name) {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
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
