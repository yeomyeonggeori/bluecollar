package loop

import (
	"strings"
)

type InstructionSection struct {
	Name         string `json:"name"`
	Body         string `json:"body"`
	IsForTheTurn bool   `json:"isForTheTurn,omitempty"`
}

type SystemInstruction struct {
	Sections []InstructionSection `json:"sections"`
}

func (systemInstruction SystemInstruction) Append(name string, body string) SystemInstruction {
	trimmedBody := strings.TrimSpace(body)
	if trimmedBody == "" {
		return systemInstruction
	}
	systemInstruction.Sections = append(systemInstruction.Sections, InstructionSection{Name: name, Body: trimmedBody})
	return systemInstruction
}

func (systemInstruction SystemInstruction) AppendForTheTurn(name string, body string) SystemInstruction {
	appended := systemInstruction.Append(name, body)
	if len(appended.Sections) > len(systemInstruction.Sections) {
		appended.Sections[len(appended.Sections)-1].IsForTheTurn = true
	}
	return appended
}

func (systemInstruction SystemInstruction) Text() string {
	return systemInstruction.textOf(func(InstructionSection) bool { return true })
}

func (systemInstruction SystemInstruction) SessionText() string {
	return systemInstruction.textOf(func(section InstructionSection) bool { return !section.IsForTheTurn })
}

func (systemInstruction SystemInstruction) TurnText() string {
	return systemInstruction.textOf(func(section InstructionSection) bool { return section.IsForTheTurn })
}

func (systemInstruction SystemInstruction) textOf(isIncluded func(InstructionSection) bool) string {
	bodies := make([]string, 0, len(systemInstruction.Sections))
	for _, section := range systemInstruction.Sections {
		if isIncluded(section) {
			bodies = append(bodies, section.Body)
		}
	}
	return strings.Join(bodies, "\n\n")
}

func (systemInstruction SystemInstruction) BytesBySection() map[string]int {
	if len(systemInstruction.Sections) == 0 {
		return nil
	}
	bytesBySection := map[string]int{}
	for _, section := range systemInstruction.Sections {
		bytesBySection[section.Name] += len(section.Body)
	}
	return bytesBySection
}
