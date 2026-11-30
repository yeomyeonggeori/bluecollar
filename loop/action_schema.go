package loop

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func replyFailureResolutionValues(hasFailureDebt bool) []string {
	if hasFailureDebt {
		return []string{failureResolutionRecoveredWithSuccess, failureResolutionNoToolFallback}
	}
	return []string{"none", failureResolutionRecoveredWithSuccess, failureResolutionNoToolFallback}
}

func replyVariantProperties(hasFailureDebt bool) map[string]any {
	return map[string]any{
		"message":               stringSchema(),
		"final":                 booleanSchema(),
		"failureResolution":     enumValuesStringSchema(replyFailureResolutionValues(hasFailureDebt)),
		"goalSatisfied":         booleanSchema(),
		"hasRemainingWork":      booleanSchema(),
		"completionEvidenceIDs": completionEvidenceSchema(),
		"qualityReview":         qualityReviewSchema(),
		"executionStateUpdate":  executionStateSchema(),
	}
}

func replyActionSchema(hasFailureDebt bool, fileDeliverDefinition toolcontract.ToolDefinition) map[string]any {
	return replyActionSchemaWithOptions(hasFailureDebt, fileDeliverDefinition, true)
}

func replyActionSchemaWithOptions(hasFailureDebt bool, fileDeliverDefinition toolcontract.ToolDefinition, allowAttachments bool) map[string]any {
	properties := replyVariantProperties(hasFailureDebt)
	properties["action"] = enumStringSchema("reply")
	if allowAttachments {
		properties["attachments"] = replyAttachmentArraySchema(fileDeliverDefinition)
	}
	properties["expectsAnswer"] = booleanSchema()
	properties["choices"] = replyChoiceArraySchema()
	properties["goalStatus"] = enumValuesStringSchema([]string{"satisfied", "in_progress"})
	return closedObjectSchema(properties)
}

func replyChoiceArraySchema() map[string]any {
	return map[string]any{"type": "array", "items": stringSchema()}
}

func replyAttachmentArraySchema(fileDeliverDefinition toolcontract.ToolDefinition) map[string]any {
	deliveredFileProperties := deliveredFilePropertySchemas(fileDeliverDefinition.InputSchema)
	return map[string]any{
		"type":        "array",
		"description": "Files listed here are attached to this reply and reach the person you are answering, in this conversation.",
		"items": closedObjectSchema(map[string]any{
			"path":     deliveredFilePropertySchema(deliveredFileProperties, "path"),
			"filename": deliveredFilePropertySchema(deliveredFileProperties, "filename"),
		}),
	}
}

func deliveredFilePropertySchemas(fileDeliverInputSchema json.RawMessage) map[string]json.RawMessage {
	var document struct {
		Properties struct {
			Files struct {
				Items struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"items"`
			} `json:"files"`
		} `json:"properties"`
	}
	if json.Unmarshal(fileDeliverInputSchema, &document) != nil {
		return nil
	}
	return document.Properties.Files.Items.Properties
}

func deliveredFilePropertySchema(deliveredFileProperties map[string]json.RawMessage, propertyName string) any {
	propertySchema, isDescribed := deliveredFileProperties[propertyName]
	if !isDescribed {
		return stringSchema()
	}
	return propertySchema
}

func delegateActionSchema() map[string]any {
	return closedObjectSchema(map[string]any{
		"action":         enumStringSchema("delegate"),
		"instruction":    stringSchema(),
		"expectedResult": stringSchema(),
	})
}

func setQualityCriteriaActionSchema() map[string]any {
	return closedObjectSchema(map[string]any{
		"action":               enumStringSchema("set_quality_criteria"),
		"qualityCriteria":      qualityCriteriaSchema(),
		"reason":               stringSchema(),
		"goalStatus":           enumValuesStringSchema([]string{"in_progress"}),
		"goalSatisfied":        booleanSchema(),
		"executionStateUpdate": executionStateSchema(),
	})
}

func failActionSchema() map[string]any {
	return closedObjectSchema(map[string]any{
		"action":               enumStringSchema("fail"),
		"message":              stringSchema(),
		"reason":               stringSchema(),
		"goalStatus":           enumValuesStringSchema([]string{"blocked"}),
		"executionStateUpdate": executionStateSchema(),
	})
}

func toolInputSchema(toolDefinition toolcontract.ToolDefinition) (any, bool) {
	if len(toolDefinition.InputSchema) == 0 {
		return nil, false
	}
	var schema map[string]any
	if json.Unmarshal(toolDefinition.InputSchema, &schema) != nil {
		return nil, false
	}
	if schema["type"] != "object" {
		return nil, false
	}
	return portableNestedSchema(schema), true
}

func portableNestedSchema(value any) any {
	document, isDocument := value.(map[string]any)
	if isDocument {
		clone := map[string]any{}
		for fieldName, fieldValue := range document {
			if fieldName == "type" && fieldValue == "integer" {
				clone[fieldName] = "number"
				continue
			}
			clone[fieldName] = portableNestedSchema(fieldValue)
		}
		if clone["type"] == "object" {
			if _, isFound := clone["properties"]; !isFound {
				clone["properties"] = map[string]any{}
			}
		}
		return clone
	}
	values, isValues := value.([]any)
	if isValues {
		clone := make([]any, 0, len(values))
		for _, item := range values {
			clone = append(clone, portableNestedSchema(item))
		}
		return clone
	}
	return value
}

func enumStringSchema(value string) map[string]any {
	return map[string]any{"type": "string", "enum": []string{value}}
}

func enumValuesStringSchema(values []string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

func stringSchema() map[string]any {
	return map[string]any{"type": "string"}
}

func booleanSchema() map[string]any {
	return map[string]any{"type": "boolean"}
}

func closedObjectSchema(properties map[string]any) map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
		"required":             sortedPropertyNames(properties),
	}
}

func nullableObjectSchema(properties map[string]any) map[string]any {
	schema := closedObjectSchema(properties)
	schema["type"] = []string{"object", "null"}
	return schema
}

func sortedPropertyNames(properties map[string]any) []string {
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func completionEvidenceSchema() map[string]any {
	return stringArraySchema(0)
}

func qualityCriteriaSchema() map[string]any {
	return stringArraySchema(0)
}

func qualityReviewSchema() map[string]any {
	return map[string]any{
		"type": "array",
		"items": closedObjectSchema(map[string]any{
			"id":          stringSchema(),
			"passed":      booleanSchema(),
			"evidenceIDs": completionEvidenceSchema(),
			"notes":       stringSchema(),
		}),
	}
}

func terminalActionUnifiedSchema(hasFailureDebt bool) map[string]any {
	properties := replyVariantProperties(hasFailureDebt)
	properties["action"] = enumValuesStringSchema([]string{"reply", "fail"})
	properties["goalStatus"] = enumValuesStringSchema([]string{"satisfied", "blocked"})
	properties["reason"] = stringSchema()
	if hasFailureDebt {
		properties["failureResolution"] = enumValuesStringSchema(append(replyFailureResolutionValues(hasFailureDebt), failureResolutionFailureReport))
	}
	return closedObjectSchema(properties)
}

func terminalNoToolsActionSchema() string {
	return mustMarshalStructuredSchema(terminalActionUnifiedSchema(true))
}

func mustMarshalStructuredSchema(schema any) string {
	document, errorValue := json.Marshal(schema)
	if errorValue != nil {
		panic(fmt.Errorf("marshal structured schema: %w", errorValue))
	}
	return string(document)
}

func recoveryDecisionSchema() string {
	return mustMarshalStructuredSchema(closedObjectSchema(map[string]any{
		"nextAction":      stringSchema(),
		"userReplyIntent": stringSchema(),
	}))
}
