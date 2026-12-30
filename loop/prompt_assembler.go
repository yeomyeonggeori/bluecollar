package loop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type PromptAssembler struct{}

type InjectedContextInput struct {
	BaseInstruction   string
	InstructionPrompt string
	SkillPrompt       string
	ToolDescription   string
	TurnStartedAt     time.Time
	EnvironmentNow    time.Time
	RuntimeRequest    AgentTurnRequest
	MemoryContext     string
	Observations      []turnObservation
	ExecutionState    ExecutionState

	ToolResultsCarriedNatively bool
}

func BuildInjectedContextMessages(input InjectedContextInput) []model.Message {
	contextInput := LLMContextInput{
		ResponseLanguage:  input.RuntimeRequest.ResponseLanguage,
		RequesterIdentity: input.RuntimeRequest.RequesterIdentity.Clone(),
		Company:           input.RuntimeRequest.Company,
		UserPrompt:        input.RuntimeRequest.Prompt,
		InputParts:        append([]AgentPart{}, input.RuntimeRequest.InputParts...),
		TurnStartedAt:     input.TurnStartedAt,
		EnvironmentNow:    input.EnvironmentNow,
		InstructionPrompt: input.InstructionPrompt,
		SkillPrompt:       input.SkillPrompt,
		ToolDescription:   input.ToolDescription,
		WorkspaceContext: WorkspaceContext{
			RootPath:          input.RuntimeRequest.WorkspaceRootPath,
			DefaultPath:       input.RuntimeRequest.WorkspaceDefaultPath,
			RequesterPersonID: input.RuntimeRequest.RequesterPersonID,
			Guidance:          input.RuntimeRequest.WorkspaceGuidance,
		},
		VisibleContext:             input.RuntimeRequest.VisibleContext,
		MemoryContext:              input.MemoryContext,
		ActiveGoal:                 input.RuntimeRequest.ActiveGoal,
		PriorTask:                  input.RuntimeRequest.PriorTask,
		ScheduledRun:               input.RuntimeRequest.ScheduledRun,
		StepBudgetContext:          input.RuntimeRequest.StepBudgetContext,
		ArtifactManifest:           input.RuntimeRequest.ArtifactManifest,
		Observations:               input.Observations,
		ExecutionState:             input.ExecutionState,
		ToolResultsCarriedNatively: input.ToolResultsCarriedNatively,
		FailureFacts:               buildFailureReportFacts(input.Observations, defaultRecoveryBudget()),
		Attachments:                attachmentsFromObservations(input.Observations),
		ToolSet:                    input.RuntimeRequest.ToolSet,
		OutcomeContract:            input.RuntimeRequest.OutcomeContract,
	}
	contextBuilder := LLMContextBuilder{}
	return compactMessages([]model.Message{
		systemMessage(input.BaseInstruction),
		systemMessage(contextBuilder.BuildUnchangingContext(contextInput)),
		systemMessage(contextBuilder.BuildChangingContext(contextInput)),
		toolResultImageContextMessage(observationsShowingTheirImages(input.Observations, 0)),
	})
}

func (promptAssembler PromptAssembler) BuildTurnMessages(request AgentTurnRequest, observations []turnObservation, baseInstruction string, toolDescription string, executionStates ...ExecutionState) []model.Message {
	return promptAssembler.buildTurnMessages(request, observations, baseInstruction, toolDescription, false, executionStates...)
}

type nativeTurnParts struct {
	sessionSystem model.Message
	exchangeTurns []model.Message
	turnContext   string
	personMessage model.Message
	changingText  string
}

func (promptAssembler PromptAssembler) buildNativeTurnParts(request AgentTurnRequest, observations []turnObservation, systemInstruction SystemInstruction, executionState ExecutionState) nativeTurnParts {
	contextInput := LLMContextInput{
		ResponseLanguage:  request.ResponseLanguage,
		RequesterIdentity: request.RequesterIdentity.Clone(),
		Company:           request.Company,
		UserPrompt:        request.Prompt,
		InputParts:        append([]AgentPart{}, request.InputParts...),
		TurnStartedAt:     request.TurnStartedAt,
		EnvironmentNow:    request.EnvironmentNow,
		InstructionPrompt: request.InstructionPrompt,
		SkillPrompt:       request.SkillPrompt,
		WorkspaceContext: WorkspaceContext{
			RootPath:          request.WorkspaceRootPath,
			DefaultPath:       request.WorkspaceDefaultPath,
			RequesterPersonID: request.RequesterPersonID,
			Guidance:          request.WorkspaceGuidance,
		},
		VisibleContext:             request.VisibleContext,
		MemoryContext:              buildMemoryContext(request.MemoryFacts),
		ActiveGoal:                 request.ActiveGoal,
		PriorTask:                  request.PriorTask,
		ScheduledRun:               request.ScheduledRun,
		StepBudgetContext:          request.StepBudgetContext,
		ArtifactManifest:           request.ArtifactManifest,
		Observations:               observations,
		ExecutionState:             executionState,
		ToolResultsCarriedNatively: true,
		FailureFacts:               buildFailureReportFacts(observations, defaultRecoveryBudget()),
		Attachments:                attachmentsFromObservations(observations),
		ToolSet:                    request.ToolSet,
		OutcomeContract:            request.OutcomeContract,
	}
	contextBuilder := LLMContextBuilder{}
	contextInput.VisibleContext = request.VisibleContext.WithoutTheExchange()
	return nativeTurnParts{
		sessionSystem: systemMessage(strings.Join(nonEmptyStrings([]string{
			systemInstruction.SessionText(),
			contextBuilder.BuildSessionContext(contextInput),
		}), "\n\n")),
		exchangeTurns: exchangeTurnMessages(request.VisibleContext.ExchangeTurns()),
		turnContext: strings.Join(nonEmptyStrings([]string{
			systemInstruction.TurnText(),
			contextBuilder.runtimeContext(contextInput),
			contextBuilder.BuildTurnContext(contextInput),
			contextBuilder.artifactManifestContext(contextInput.ArtifactManifest),
		}), "\n\n"),
		personMessage: userMessageFromPromptAndParts(request.PromptAsBriefed(), request.InputParts),
		changingText:  contextBuilder.BuildNativeStepContext(contextInput),
	}
}

func exchangeTurnMessages(turns []agentcontract.ExchangeTurn) []model.Message {
	messages := make([]model.Message, 0, len(turns))
	for _, turn := range turns {
		role := "user"
		if turn.IsFromTheAgent {
			role = "assistant"
		}
		messages = append(messages, model.Message{Role: role, Content: turn.Text})
	}
	return messages
}

func (promptAssembler PromptAssembler) buildTurnMessages(request AgentTurnRequest, observations []turnObservation, baseInstruction string, toolDescription string, toolResultsCarriedNatively bool, executionStates ...ExecutionState) []model.Message {
	executionState := ExecutionState{}
	if len(executionStates) > 0 {
		executionState = executionStates[0]
	}
	messages := BuildInjectedContextMessages(InjectedContextInput{
		BaseInstruction:   baseInstruction,
		InstructionPrompt: request.InstructionPrompt,
		SkillPrompt:       request.SkillPrompt,
		ToolDescription:   toolDescription,
		TurnStartedAt:     request.TurnStartedAt,
		EnvironmentNow:    request.EnvironmentNow,
		RuntimeRequest:    request,
		MemoryContext:     buildMemoryContext(request.MemoryFacts),
		Observations:      observations,
		ExecutionState:    executionState,

		ToolResultsCarriedNatively: toolResultsCarriedNatively,
	})
	messages = append(messages, userMessageFromPromptAndParts(request.PromptAsBriefed(), request.InputParts))
	return messages
}

func userMessageFromPromptAndParts(prompt string, inputParts []AgentPart) model.Message {
	if len(inputParts) == 0 {
		return model.Message{Role: "user", Content: strings.TrimSpace(prompt)}
	}
	parts := []AgentPart{}
	if strings.TrimSpace(prompt) != "" {
		parts = append(parts, TextAgentPart(prompt))
	}
	parts = append(parts, inputParts...)
	llmParts := AgentPartsToLLMParts(parts)
	if len(llmParts) == 0 {
		return model.Message{Role: "user", Content: strings.TrimSpace(prompt)}
	}
	return model.Message{Role: "user", Parts: llmParts}
}

func buildInstructionContext(instructionPrompt string) string {
	if strings.TrimSpace(instructionPrompt) == "" {
		return ""
	}
	return "Workspace instructions and available skill references:\n" + strings.TrimSpace(instructionPrompt)
}

func systemMessage(content string) model.Message {
	return model.Message{Role: "system", Content: strings.TrimSpace(content)}
}

func toolResultContextText(observations []turnObservation) string {
	items := toolResultContextItems(observations)
	if len(items) == 0 {
		return ""
	}
	body := marshalEventBody(items)
	return "Tool result context. This is the model-visible representation of tool outputs; use it for the next action instead of guessing from progress labels:\n" + body
}

func imageBudgetTokens(contextWindowTokens int) int {
	return compactionTriggerTokenThreshold(contextWindowTokens) / 2
}

func observationsShowingTheirImages(observations []turnObservation, contextWindowTokens int) []turnObservation {
	budget := imageBudgetTokens(contextWindowTokens)
	firstShown, shownImages, shownTokens := 0, 0, 0
	for index, observation := range observations {
		shownImages += countImageAttachments(observation)
		shownTokens += observationImageTokens(observation)
		if shownTokens <= budget || shownImages <= maxProgressObservations {
			continue
		}
		for shownTokens > budget/2 && shownImages > maxProgressObservations/2 && firstShown < index {
			shownImages -= countImageAttachments(observations[firstShown])
			shownTokens -= observationImageTokens(observations[firstShown])
			firstShown++
		}
	}
	return observations[firstShown:]
}

func observationImageTokens(observation turnObservation) int {
	tokens := 0
	for _, attachment := range observation.Attachments {
		if isImageAttachment(attachment) {
			tokens += imageTokens(strings.TrimSpace(attachment.ContentBase64))
		}
	}
	return tokens
}

// Decided on the whole history, before anything is trimmed from it, so that trimming a later
// step never makes room for an image the model already stopped seeing.
func withoutImagesThatLeft(observations []turnObservation, contextWindowTokens int) []turnObservation {
	shown := append([]turnObservation{}, observations...)
	leftCount := len(observations) - len(observationsShowingTheirImages(observations, contextWindowTokens))
	for index := range shown[:leftCount] {
		shown[index].Attachments = slices.DeleteFunc(append([]toolcontract.FileAttachment{}, shown[index].Attachments...), isImageAttachment)
	}
	return shown
}

func countImageAttachments(observation turnObservation) int {
	count := 0
	for _, attachment := range observation.Attachments {
		if isImageAttachment(attachment) {
			count++
		}
	}
	return count
}

func isImageAttachment(attachment toolcontract.FileAttachment) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(attachment.ContentType)), "image/")
}

func toolResultImageContextMessage(observations []turnObservation) model.Message {
	message := model.Message{Role: "user"}
	for _, observation := range observations {
		for index, attachment := range observation.Attachments {
			if !isImageAttachment(attachment) || strings.TrimSpace(attachment.ContentBase64) == "" {
				continue
			}
			message.Parts = append(message.Parts, model.MessagePart{
				Type:       "image",
				MimeType:   strings.TrimSpace(attachment.ContentType),
				DataBase64: strings.TrimSpace(attachment.ContentBase64),
				Text:       observation.ObservationID + ":" + fmt.Sprintf("%d", index),
			})
		}
	}
	if len(message.Parts) == 0 {
		return model.Message{}
	}
	message.Content = "Tool result images for the next answer. Inspect these image parts directly; do not infer visual details from filenames or progress text."
	return message
}

func compactMessages(messages []model.Message) []model.Message {
	result := []model.Message{}
	for _, message := range messages {
		trimmedContent := strings.TrimSpace(message.Content)
		if trimmedContent == "" && len(message.Parts) == 0 {
			continue
		}
		result = append(result, model.Message{Role: message.Role, Content: trimmedContent, Parts: append([]model.MessagePart{}, message.Parts...)})
	}
	return result
}

func buildWorkspaceContextDescription(request AgentTurnRequest) string {
	if strings.TrimSpace(request.WorkspaceDefaultPath) == "" {
		return ""
	}
	lines := []string{
		"Your shell starts in " + strings.TrimSpace(request.WorkspaceDefaultPath) + " and stays there between commands. You do not need to discover where you are.",
		"Terminal commands run as the requester POSIX identity; ~ is your Linux home ($HOME) and your private workspace, and the same ~ path works in a tool path field and in a shell command.",
		"A concrete POSIX path under your home also resolves, so open one you see in ls output instead of giving up.",
		"If unsure, inspect access from a working directory such as ~: id; pwd; ls -ld .; stat -c '%A %U %G %n' .; test -w .",
	}
	lines = append(lines, nonEmptyStrings(request.WorkspaceGuidance)...)
	return strings.Join(lines, "\n")
}

func buildObservationContext(observations []turnObservation, toolResultsCarriedNatively bool) string {
	if len(observations) == 0 || toolResultsCarriedNatively {
		return ""
	}
	ledger := recentProgressObservations(observations)
	body := marshalEventBody(ledger)
	if len(body) > progressMessageLimit {
		body = body[:progressMessageLimit] + "\n[trimmed]"
	}
	return "Relevant observation ledger so far:\n" + body
}

func progressLedgerHeading(toolResultsCarriedNatively bool) string {
	if toolResultsCarriedNatively {
		return "Progress ledger. This indexes what has already happened by observationID; each result is on the call that produced it:\n"
	}
	return "Progress ledger. This is the compact source of truth for what has already happened; raw tool output is intentionally omitted:\n"
}

func withoutTranscriptDetails(observations []ProgressObservation) []ProgressObservation {
	stripped := make([]ProgressObservation, 0, len(observations))
	for _, observation := range observations {
		observation.Summary = ""
		observation.AttemptFingerprint = ""
		stripped = append(stripped, observation)
	}
	return stripped
}

func withoutToolInputs(entries []attemptLedgerEntry) []attemptLedgerEntry {
	stripped := make([]attemptLedgerEntry, 0, len(entries))
	for _, entry := range entries {
		entry.ToolInputKey = ""
		entry.AttemptFingerprint = ""
		stripped = append(stripped, entry)
	}
	return stripped
}

func withoutDuplicateFileBodies(fileContexts []ProgressFileContext) []ProgressFileContext {
	stripped := make([]ProgressFileContext, 0, len(fileContexts))
	for _, fileContext := range fileContexts {
		fileContext.Summary = ""
		fileContext.Snippet = ""
		fileContext.MarkdownPreview = ""
		stripped = append(stripped, fileContext)
	}
	return stripped
}

func buildProgressContext(request AgentTurnRequest, observations []turnObservation, toolResultsCarriedNatively bool) string {
	progress := buildTurnProgress(observations)
	if len(observations) == 0 {
		progress.RemainingWork = "No tool work has been attempted yet."
	}
	if toolResultsCarriedNatively {
		progress.CompletedSteps = withoutTranscriptDetails(progress.CompletedSteps)
		progress.FailedOrBlockedSteps = withoutTranscriptDetails(progress.FailedOrBlockedSteps)
		progress.RecentFiles = withoutDuplicateFileBodies(progress.RecentFiles)
		progress.AttemptLedger = withoutToolInputs(progress.AttemptLedger)
		if progress.FailureDebt != nil {
			progress.FailureDebt.AttemptFingerprint = ""
		}
	}
	body := marshalEventBody(progress)
	if len(body) > progressMessageLimit {
		body = body[:progressMessageLimit] + "\n[trimmed]"
	}
	return progressLedgerHeading(toolResultsCarriedNatively) + body
}
