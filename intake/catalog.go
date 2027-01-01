package intake

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const entryDescriptionByteLimit = 1000
const shelfByteLimit = 2000
const shelvedDescriptionLength = 60

type catalogEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`

	sourceName string
	isClipped  bool
}

type catalogShelf struct {
	Name     string   `json:"name"`
	Contents []string `json:"contents"`

	entries []catalogEntry
}

type catalogSubject struct {
	catalogName      string
	questionPrefix   string
	entryInquiry     string
	shelfInquiry     string
	entryGuidance    string
	shelfGuidance    string
	trueDescription  string
	falseDescription string
}

const likelihoodGuidanceReference = " Judge it by likelihoodGuidance in the state."

var toolCatalog = catalogSubject{
	catalogName:    "tools",
	questionPrefix: agentcontract.IntakeQuestionPrefixTool,
	entryInquiry:   "Will the work call %s?",
	shelfInquiry:   "Will the work call a tool on %s?",
	entryGuidance: "Every question of the form \"Will the work call <tool>?\" names one tool from catalog, whose description says what that tool does. " +
		"Answer with how likely the work this message asks for is to call that tool at any point before the work is done, not only as its first step: the tools the later steps need count too. " +
		"When the visible conversation shows an artifact already created for this sender, an edit to it uses that artifact's read and edit tools rather than its create tool. " +
		"Do not raise a tool because it exists, because its name shares a word with the message, or because it might conceivably help; raise it when the work plainly needs what the tool does. " +
		"Raise nothing when the message needs no tool at all.",
	shelfGuidance: "Every question of the form \"Will the work call a tool on <shelf>?\" names one shelf from shelves, whose contents are tools, each with how its description begins. " +
		"Answer with how likely the work this message asks for is to call at least one of them at any point before the work is done, not only as its first step. " +
		"Do not raise a shelf because a name on it shares a word with the message; raise it when the work plainly needs what one of its tools does. " +
		"Raise nothing when the message needs no tool at all.",
	trueDescription:  "the work plainly needs what that tool does",
	falseDescription: "its name merely shares a word with the message, or it might conceivably help",
}

var skillCatalog = catalogSubject{
	catalogName:    "skills",
	questionPrefix: agentcontract.IntakeQuestionPrefixSkill,
	entryInquiry:   "Will the work follow %s?",
	shelfInquiry:   "Will the work follow a skill on %s?",
	entryGuidance: "Every question of the form \"Will the work follow <skill>?\" names one skill from catalog, whose description says what work its instructions guide. " +
		"Answer with how likely the work this message asks for is to need that skill's instructions at any point before the work is done. " +
		"Do not raise a skill because its name shares a word with the message or because it might conceivably help; raise it when the work plainly is what the skill describes. " +
		"Raise nothing when the message needs no skill at all.",
	shelfGuidance: "Every question of the form \"Will the work follow a skill on <shelf>?\" names one shelf from shelves, whose contents are skills, each with how its description begins. " +
		"Answer with how likely the work this message asks for is to need the instructions of at least one of them at any point before the work is done. " +
		"Do not raise a shelf because a name on it shares a word with the message; raise it when the work plainly is what one of its skills is for. " +
		"Raise nothing when the message needs no skill at all.",
	trueDescription:  "the work plainly is what that skill describes",
	falseDescription: "its name merely shares a word with the message, or it might conceivably help",
}

func (subject catalogSubject) entryQuestion(about string, entryName string) model.DecisionQuestion {
	return subject.question(about + fmt.Sprintf(subject.entryInquiry, entryName))
}

func (subject catalogSubject) shelfQuestion(about string, shelfName string) model.DecisionQuestion {
	return subject.question(about + fmt.Sprintf(subject.shelfInquiry, shelfName))
}

func (subject catalogSubject) question(inquiry string) model.DecisionQuestion {
	return model.NoulQuestion{
		Instructions:     inquiry + likelihoodGuidanceReference,
		TrueDescription:  subject.trueDescription,
		FalseDescription: subject.falseDescription,
	}.Question()
}

func toolEntriesOf(request turnclassification.IntakeDecisionRequest) []catalogEntry {
	definitionByName := map[string]toolcontract.ToolDefinition{}
	if request.ToolSet != nil {
		for _, definition := range request.ToolSet.ListRegisteredToolDefinitions() {
			definitionByName[strings.TrimSpace(definition.Name)] = definition
		}
	}
	entries := []catalogEntry{}
	for _, toolName := range resolveCallableToolNames(request) {
		definition := definitionByName[toolName]
		entries = append(entries, newCatalogEntry(toolName, definition.Description, definition.ProviderID))
	}
	return entries
}

func skillEntriesOf(skills []agentcontract.SkillInstruction) []catalogEntry {
	entries := make([]catalogEntry, 0, len(skills))
	for _, skill := range skills {
		if name := strings.TrimSpace(skill.Name); name != "" {
			entries = append(entries, newCatalogEntry(name, strings.Join(nonEmptyTexts(skill.Description, skill.WhenToUse), " "), folderOfSkills(skill.Source.Path)))
		}
	}
	return entries
}

func folderOfSkills(documentPath string) string {
	return path.Dir(path.Dir(strings.ReplaceAll(strings.TrimSpace(documentPath), "\\", "/")))
}

func newCatalogEntry(name string, description string, sourceName string) catalogEntry {
	clippedDescription := clippedToBytes(strings.TrimSpace(description), entryDescriptionByteLimit)
	return catalogEntry{
		Name:        name,
		Description: clippedDescription,
		sourceName:  strings.TrimSpace(sourceName),
		isClipped:   len(clippedDescription) < len(strings.TrimSpace(description)),
	}
}

func nonEmptyTexts(texts ...string) []string {
	kept := []string{}
	for _, text := range texts {
		if trimmedText := strings.TrimSpace(text); trimmedText != "" {
			kept = append(kept, trimmedText)
		}
	}
	return kept
}

func clippedToBytes(text string, byteLimit int) string {
	if len(text) <= byteLimit {
		return text
	}
	clippedText := text[:byteLimit]
	for len(clippedText) > 0 && !utf8.ValidString(clippedText) {
		clippedText = clippedText[:len(clippedText)-1]
	}
	return clippedText
}

func shelvesOf(entries []catalogEntry) []catalogShelf {
	shelves := []catalogShelf{}
	for _, neighbours := range entriesBySource(entries) {
		if len(shelves) == 0 || !shelves[len(shelves)-1].hasRoomFor(neighbours...) {
			shelves = append(shelves, newShelf(len(shelves)+1))
		}
		for _, entry := range neighbours {
			if !shelves[len(shelves)-1].hasRoomFor(entry) {
				shelves = append(shelves, newShelf(len(shelves)+1))
			}
			shelves[len(shelves)-1].add(entry)
		}
	}
	return shelves
}

func newShelf(number int) catalogShelf {
	return catalogShelf{Name: fmt.Sprintf("shelf-%d", number)}
}

func (shelf catalogShelf) hasRoomFor(entries ...catalogEntry) bool {
	if len(shelf.entries) == 0 {
		return true
	}
	byteCount := 0
	for _, entry := range append(append([]catalogEntry{}, shelf.entries...), entries...) {
		byteCount += len(entry.shelvedText())
	}
	return byteCount <= shelfByteLimit
}

func (shelf *catalogShelf) add(entry catalogEntry) {
	shelf.Contents = append(shelf.Contents, entry.shelvedText())
	shelf.entries = append(shelf.entries, entry)
}

func (entry catalogEntry) shelvedText() string {
	description := []rune(entry.Description)
	if len(description) > shelvedDescriptionLength {
		description = description[:shelvedDescriptionLength]
	}
	return strings.TrimSuffix(entry.Name+": "+string(description), ": ")
}

func entriesBySource(entries []catalogEntry) [][]catalogEntry {
	arranged := append([]catalogEntry{}, entries...)
	sort.SliceStable(arranged, func(left int, right int) bool {
		if arranged[left].sourceName != arranged[right].sourceName {
			return arranged[left].sourceName < arranged[right].sourceName
		}
		return arranged[left].Name < arranged[right].Name
	})
	bySource := [][]catalogEntry{}
	for index, entry := range arranged {
		if index == 0 || entry.sourceName != arranged[index-1].sourceName {
			bySource = append(bySource, nil)
		}
		bySource[len(bySource)-1] = append(bySource[len(bySource)-1], entry)
	}
	return bySource
}
