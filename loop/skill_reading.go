package loop

import (
	"context"
	"strings"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

const (
	overTextLimitReason   = "over_text_limit"
	textUnavailableReason = "text_unavailable"
)

type skillReading struct {
	written   []SkillInstruction
	unwritten []unwrittenSkill
}

type unwrittenSkill struct {
	SkillInstruction
	reason string
}

func readSkillsWithin(ctx context.Context, byteLimit int, skillInstructions []SkillInstruction) skillReading {
	reading := skillReading{}
	byteCount := 0
	for _, skillInstruction := range skillInstructions {
		if byteCount > byteLimit {
			reading.leaveOut(skillInstruction, overTextLimitReason)
			continue
		}
		writtenSkill, errorValue := skillInstruction.WrittenOut(ctx)
		if errorValue != nil {
			reading.leaveOut(skillInstruction, textUnavailableReason+": "+errorValue.Error())
			continue
		}
		if byteCount += len(writtenSkill.Prompt); byteCount > byteLimit {
			reading.leaveOut(skillInstruction, overTextLimitReason)
			continue
		}
		reading.written = append(reading.written, writtenSkill)
	}
	return reading
}

func (reading *skillReading) leaveOut(skillInstruction SkillInstruction, reason string) {
	reading.unwritten = append(reading.unwritten, unwrittenSkill{SkillInstruction: skillInstruction, reason: reason})
}

func (reading skillReading) prompt() string {
	return strings.Join(nonEmptyStrings([]string{buildSelectedSkillInstructionPrompt(reading.written), reading.unwrittenPrompt()}), "\n\n")
}

func (reading skillReading) unwrittenPrompt() string {
	if len(reading.unwritten) == 0 {
		return ""
	}
	lines := []string{"These skills fit the request too and are not written out here. Read one by its exact name with " + toolcontract.SkillSearchToolName + " when the work turns to it:"}
	for _, unwritten := range reading.unwritten {
		lines = append(lines, "- "+strings.TrimSpace(unwritten.Name)+": "+strings.TrimSpace(unwritten.Description))
	}
	return strings.Join(lines, "\n")
}

func (reading skillReading) sources() []InstructionSource {
	sources := []InstructionSource{}
	for _, skillInstruction := range reading.written {
		sources = append(sources, skillInstruction.Source)
	}
	return sources
}

func (reading skillReading) decisions(profileName string, selectionReason string) []SkillSelectionDecision {
	decisions := []SkillSelectionDecision{}
	for _, skillInstruction := range reading.written {
		decisions = append(decisions, selectedSkillDecision(skillInstruction, profileName, selectionReason))
	}
	for _, unwritten := range reading.unwritten {
		decisions = append(decisions, unwrittenSkillDecision(unwritten, profileName))
	}
	return decisions
}
