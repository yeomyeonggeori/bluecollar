package intake

import (
	"encoding/json"

	"github.com/yeomyeonggeori/bluecollar/llmcalls"
	"github.com/yeomyeonggeori/bluecollar/turnclassification"
	"github.com/yeomyeonggeori/blueprotocol/agentcontract"
)

type decisionCallContext struct {
	errorValue           error
	decisions            turnclassification.IntakeDecisions
	messageIDs           []string
	input                json.RawMessage
	attachmentsDescribed bool
	catalogChoice        *agentcontract.CatalogChoiceRecord
}

func observerOf(callLedger *llmcalls.IntakeCallLedger) agentcontract.LLMCallObserver {
	if callLedger == nil {
		return nil
	}
	return callLedger.Observe
}

func recordDecisionCalls(observe agentcontract.LLMCallObserver, calls []decisionCall, callContext decisionCallContext) {
	if observe == nil {
		return
	}
	for index, call := range calls {
		observe(decisionLLMCallRecord(call, decidedCallContext(callContext, index)))
	}
}

func decidedCallContext(callContext decisionCallContext, index int) decisionCallContext {
	if index == 0 {
		return callContext
	}
	return decisionCallContext{errorValue: callContext.errorValue, messageIDs: callContext.messageIDs}
}

func decisionLLMCallRecord(call decisionCall, callContext decisionCallContext) agentcontract.LLMCallRecord {
	record := agentcontract.DecisionCallRecord(call.request, call.response, call.latency, firstError(call.errorValue, callContext.errorValue))
	record.CatalogChoice = callContext.catalogChoice
	record.DecidedMessageIDs = callContext.messageIDs
	record.AttachmentsDescribed = callContext.attachmentsDescribed
	record.AttachmentDescriptions = attachmentDescriptionsOf(callContext.decisions)
	record.Input = callContext.input
	if call.wasCut {
		record.UsedFallback = true
		record.FallbackReason = "the first ask was cut at the measured patience and asked again"
	}
	return record.WithWireExchange(call.wireExchange)
}

func (choice catalogChoice) record(observe agentcontract.LLMCallObserver, messageKeys []string) {
	recordDecisionCalls(observe, choice.calls, decisionCallContext{catalogChoice: choice.summary(messageKeys)})
}

func (choice catalogChoice) summary(messageKeys []string) *agentcontract.CatalogChoiceRecord {
	record := agentcontract.CatalogChoiceRecord{
		Catalog:              choice.subject.catalogName,
		ProbabilityThreshold: likelyEntryProbabilityThreshold,
		CandidateCount:       len(choice.entries),
		ShelfCount:           choice.shelfCount,
		OpenShelfCount:       choice.openShelfCount,
		Probabilities:        map[string]float64{},
	}
	for _, call := range choice.calls {
		record.BatchByteCounts = append(record.BatchByteCounts, decisionRequestByteCount(call.request))
		if call.errorValue != nil {
			record.FailedRequestCount++
		}
	}
	for _, entry := range choice.entries {
		if entry.isClipped {
			record.ClippedDescriptionCount++
		}
	}
	for _, messageKey := range messageKeys {
		for name, probability := range choice.probabilities(messageKey) {
			if probability >= recordedProbabilityFloor {
				record.Probabilities[messageKey+"."+name] = probability
			}
		}
		for _, name := range choice.likelyNames(messageKey) {
			record.SelectedNames = append(record.SelectedNames, messageKey+"."+name)
		}
	}
	return &record
}

func attachmentDescriptionsOf(decisions turnclassification.IntakeDecisions) []string {
	descriptions := []string{}
	for _, decision := range decisions.Messages {
		descriptions = append(descriptions, decision.AttachmentDescriptions()...)
	}
	if len(descriptions) == 0 {
		return nil
	}
	return descriptions
}

func decidedMessageIDs(messages []turnclassification.IntakeDecisionMessage) []string {
	messageIDs := make([]string, 0, len(messages))
	for _, message := range messages {
		messageIDs = append(messageIDs, message.MessageID)
	}
	return messageIDs
}

func decisionInput(request turnclassification.IntakeDecisionRequest) json.RawMessage {
	request.AvailableSkills = skillsWithoutTheirText(request.AvailableSkills)
	document, errorValue := json.Marshal(request)
	if errorValue != nil {
		return nil
	}
	return document
}

func skillsWithoutTheirText(skills []agentcontract.SkillInstruction) []agentcontract.SkillInstruction {
	named := make([]agentcontract.SkillInstruction, 0, len(skills))
	for _, skill := range skills {
		named = append(named, agentcontract.SkillInstruction{Name: skill.Name})
	}
	return named
}
