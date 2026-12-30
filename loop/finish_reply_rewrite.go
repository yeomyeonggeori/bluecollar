package loop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yeomyeonggeori/bluecollar/toolexposure"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
	"github.com/yeomyeonggeori/blueprotocol/model"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

type finishReplyRewrite struct {
	unmet         []string
	awaiting      []string
	undelivered   []string
	deliveryNotes []string
	unsettled     string
	missingLinks  []string
	carried       []toolcontract.FileAttachment
	sideEffects   []sideEffect
	lookups       []changeLookup
}

func (rewrite finishReplyRewrite) leavesChangesUnmet() bool {
	return len(rewrite.unmet) > 0 || len(rewrite.awaiting) > 0 || len(rewrite.undelivered) > 0
}

func (rewrite finishReplyRewrite) leavesWorkUndone() bool {
	return rewrite.unsettled != "" || rewrite.leavesChangesUnmet()
}

func (rewrite finishReplyRewrite) isNeeded() bool {
	return rewrite.leavesWorkUndone() || len(rewrite.deliveryNotes)+len(rewrite.missingLinks) > 0
}

func (rewrite finishReplyRewrite) schemaName() string {
	if rewrite.leavesWorkUndone() {
		return unmetChangesReplySchemaName
	}
	return deliveryNotesReplySchemaName
}

func (agentTurnRunner *AgentTurnRunner) replyForFinish(ctx context.Context, taskRunID string, request AgentTurnRequest, state *agentTaskState, completionGateResult completionGateResult, reply string) (string, []toolcontract.FileAttachment) {
	carried := completionGateResult.Attachments
	rewrite := finishReplyRewrite{deliveryNotes: latestDeliveryNotes(state.Observations, carried), unsettled: completionGateResult.Unsettled, missingLinks: completionGateResult.MissingLinks, carried: carried}
	if completionGateResult.leavesChangesUnmet() {
		check := *completionGateResult.ChangeCheck
		rewrite.unmet, rewrite.awaiting, rewrite.undelivered = changesOnlyWorkCanFinish(check), check.AwaitsRequester, check.AwaitsDelivery
	}
	if completionGateResult.leavesWorkUndone() {
		location := companyLocation(request.Company.TimeZone)
		rewrite.sideEffects = sideEffects(request.ToolSet, state.Observations, location)
		rewrite.lookups = changeLookups(request.ToolSet, state.Observations, location)
	}
	if !rewrite.isNeeded() {
		return reply, rewrite.carried
	}
	return agentTurnRunner.rewriteFinishReply(ctx, taskRunID, request, reply, rewrite), rewrite.carried
}

func (agentTurnRunner *AgentTurnRunner) rewriteFinishReply(ctx context.Context, taskRunID string, request AgentTurnRequest, reply string, rewrite finishReplyRewrite) string {
	chatCompleter, isAvailable := model.ResolveTextChatCompleter(agentTurnRunner.languageModel)
	if !isAvailable {
		return agentTurnRunner.replyNotRewritten(taskRunID, reply, rewrite, errors.New("text chat completion unavailable"))
	}
	response, errorValue := chatCompleter.GenerateChatCompletion(ctx, model.ChatCompletionRequest{
		SchemaName: rewrite.schemaName(),
		Messages:   []model.ChatCompletionMessage{{Role: "user", Content: buildFinishReplyRewritePrompt(request, reply, rewrite)}},
	})
	rewritten := ""
	if errorValue == nil {
		rewritten, errorValue = model.ChatCompletionText(response)
	}
	if errorValue != nil || strings.TrimSpace(rewritten) == "" {
		return agentTurnRunner.replyNotRewritten(taskRunID, reply, rewrite, errorValue)
	}
	return strings.TrimSpace(rewritten)
}

func (agentTurnRunner *AgentTurnRunner) replyNotRewritten(taskRunID string, reply string, rewrite finishReplyRewrite, errorValue error) string {
	agentTurnRunner.appendEvent(taskRunID, agentcontract.TaskEventAgentCompletionReplyFailed, marshalEventBody(map[string]any{
		"stage":         rewrite.schemaName(),
		"error":         fmt.Sprint(errorValue),
		"unmet":         rewrite.unmet,
		"awaiting":      rewrite.awaiting,
		"deliveryNotes": rewrite.deliveryNotes,
	}))
	return rawRewrittenReply(reply, rewrite)
}

func rawRewrittenReply(reply string, rewrite finishReplyRewrite) string {
	sections := []string{reply}
	if rewrite.leavesChangesUnmet() {
		sections = append(sections, unmetChangesMessage(changeCheck{Unmet: slices.Concat(rewrite.unmet, rewrite.awaiting, rewrite.undelivered), AwaitsRequester: rewrite.awaiting}))
	}
	return strings.Join(nonEmptyStrings(slices.Concat(sections, rewrite.deliveryNotes, []string{rewrite.unsettled}, rewrite.missingLinks)), "\n\n")
}

func changesOnlyWorkCanFinish(check changeCheck) []string {
	var unmet []string
	for _, change := range check.Unmet {
		if !slices.Contains(check.AwaitsRequester, change) && !slices.Contains(check.AwaitsDelivery, change) {
			unmet = append(unmet, change)
		}
	}
	return unmet
}

func latestDeliveryNotes(observations []turnObservation, carried []toolcontract.FileAttachment) []string {
	notes := []string{}
	for _, attachment := range carried {
		if delivery, isFound := latestDeliveryOf(observations, attachment.DevicePath); isFound {
			notes = appendUniqueStrings(notes, delivery.ReplyNotes...)
		}
	}
	return notes
}

func latestDeliveryOf(observations []turnObservation, devicePath string) (turnObservation, bool) {
	for index := len(observations) - 1; index >= 0; index-- {
		observation := observations[index]
		if toolexposure.IsArtifactDeliveryTool(observation.Tool) && !observation.Failed() && hasAttachmentDevicePath(observation.Attachments, devicePath) {
			return observation, true
		}
	}
	return turnObservation{}, false
}

func buildFinishReplyRewritePrompt(request AgentTurnRequest, reply string, rewrite finishReplyRewrite) string {
	sections := []string{"You are " + request.AgentIdentity.DisplayName() + ", and the request is addressed to you: a mention of you names who is asked, never a person the work is for. Rewrite the final user-facing reply below."}
	if len(rewrite.unmet) > 0 {
		sections = append(sections, "It was written as though every asked change were done, but a check did not find these carried out, and nothing has changed since:\n"+bulletList(rewrite.unmet)+"\nThe check can be wrong, so settle each one by the calls and lookups below, never by what the reply says. Where they show the change done, or already so, keep what the reply says of it. Where they show it done differently, show it failed, or do not show it, say plainly what was not done or what differs, without claiming it is done.")
	}
	if len(rewrite.awaiting) > 0 {
		sections = append(sections, "These asked changes need information the person has not given and nothing the work read supports, so the work left that information out instead of making it up:\n"+bulletList(rewrite.awaiting)+"\nFor each, name the information that is missing and offer to complete the work once the person gives it, without claiming it is done.")
	}
	if len(rewrite.undelivered) > 0 {
		sections = append(sections, "These asked changes were made in a file that was never sent, so the person has nothing to open:\n"+bulletList(rewrite.undelivered)+"\nSay first and plainly that the file is not attached, then what was changed in it, and that they can ask for the file. Never say it is attached, sent or ready to open.")
	}
	if len(rewrite.deliveryNotes) > 0 {
		sections = append(sections, "The latest delivery of each file it carries reports what that file now holds, which the reply must tell the person:\n"+bulletList(rewrite.deliveryNotes)+"\nSay each of these, and describe the files only as these reports and the reply agree. A value the delivery left blank is gone from the file: never quote it, describe it as present or offer it back; offer to fill it in once the person gives it.")
	}
	if len(rewrite.missingLinks) > 0 {
		sections = append(sections, "This work made what these addresses open, and the reply gives none of them:\n"+bulletList(rewrite.missingLinks)+"\nGive the one that opens what the person asked for, exactly as written.")
	}
	if rewrite.unsettled != "" {
		sections = append(sections, "The work ended with this unsettled:\n"+rewrite.unsettled+"\nSay plainly what it leaves undone, in the person's terms, without claiming it is done.")
	}
	if rewrite.leavesWorkUndone() {
		sections = append(sections, sideEffectsFact(rewrite.sideEffects), lookupsFact(rewrite.lookups))
	}
	return strings.Join(append(sections,
		responseLanguageInstruction(request.ResponseLanguage),
		"Keep the rest of what the reply reports about the work. Do not add anything neither the reply nor the lists above state, and do not mention the checks, the records or the lists above.",
		agentcontract.PeopleReadWhatTheyRecognize,
		agentcontract.NothingRunsAfterTheLastWord,
		finishReplyFilesFact(rewrite.carried, rewrite.leavesWorkUndone()),
		"Original request:\n"+completionReplyOriginalRequest(request),
		"Reply:\n"+reply,
	), "\n\n")
}

func sideEffectsFact(calls []sideEffect) string {
	if len(calls) == 0 {
		return "Calls this work made that change things: none."
	}
	return "Calls this work made that change things, in order. A call that succeeded did what it shows, so never say a change it recorded was not made, not saved or not found, and describe it only as shown; a call that did not succeed changed nothing:\n" + marshalEventBody(calls)
}

func lookupsFact(lookups []changeLookup) string {
	if len(lookups) == 0 {
		return "Lookups this work made: none."
	}
	return "What this work last looked up, in order, as it stood when read:\n" + marshalEventBody(lookups)
}

func bulletList(items []string) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	return strings.Join(lines, "\n")
}

func finishReplyFilesFact(carried []toolcontract.FileAttachment, hasUnmetChanges bool) string {
	filenames := failureReportAttachmentFilenames(carried)
	if len(filenames) == 0 {
		return "Files this reply carries: none. Do not say a file is attached."
	}
	fact := "Files this reply carries: " + strings.Join(filenames, ", ") + ". They were made and are attached to this reply, so never say they were not made, not attached or missing."
	if !hasUnmetChanges {
		return fact
	}
	return fact + " Where an asked change is about one of these files, say the file is attached and ask the person to check it against those words, because it may not hold everything they ask for."
}
