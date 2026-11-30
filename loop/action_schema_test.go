package loop

import (
	"encoding/json"
	"sort"
	"strconv"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/yeomyeonggeori/blueprotocol/toolcontract"
)

func TestActionSchemasRecursivelyCloseEveryObject(t *testing.T) {
	toolDefinitions := []toolcontract.ToolDefinition{{
		Name: "test_create",
		InputSchema: json.RawMessage(`{
			"type":"object",
			"properties":{
				"content":{
					"type":"object",
					"properties":{"title":{"type":"string"}},
					"additionalProperties":false
				}
			},
			"additionalProperties":false
		}`),
	}}
	schemaDocuments := map[string]string{
		"terminal no tools": terminalNoToolsActionSchema(),
		"recovery decision": recoveryDecisionSchema(),
	}
	for _, tool := range actionToolsForDefinitions(t, toolDefinitions, actionMenu{canReply: true, canFail: true, canSetQualityCriteria: true, hasFailureDebt: true}) {
		schemaDocuments["agent action tool "+tool.Function.Name] = string(tool.Function.Parameters)
	}

	for schemaName, schemaDocument := range schemaDocuments {
		t.Run(schemaName, func(t *testing.T) {
			var schemaValue any
			if errorValue := json.Unmarshal([]byte(schemaDocument), &schemaValue); errorValue != nil {
				t.Fatal(errorValue)
			}
			assertEveryObjectSchemaIsClosed(t, schemaValue)
		})
	}
}

func legacyRootOneOfFinalizerSchema(hasFailureDebt bool) string {
	return mustMarshalStructuredSchema(map[string]any{"oneOf": []any{replyActionSchema(hasFailureDebt, toolcontract.ToolDefinition{}), failActionSchema()}})
}

func TestTerminalActionSchemasAreFlatAndSmallerThanTheLegacyRootOneOf(t *testing.T) {
	cases := []struct {
		name           string
		hasFailureDebt bool
		flatSchema     string
		legacySchema   string
	}{
		{name: "terminal no tools", hasFailureDebt: true, flatSchema: terminalNoToolsActionSchema(), legacySchema: legacyRootOneOfFinalizerSchema(true)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var flatDocument map[string]any
			if errorValue := json.Unmarshal([]byte(testCase.flatSchema), &flatDocument); errorValue != nil {
				t.Fatalf("expected flat schema json: %v", errorValue)
			}
			if _, hasOneOf := flatDocument["oneOf"]; hasOneOf {
				t.Fatalf("expected a flat schema without a root oneOf, got %s", testCase.flatSchema)
			}
			if flatDocument["type"] != "object" {
				t.Fatalf("expected a flat closed object schema, got %s", testCase.flatSchema)
			}
			if flatDocument["additionalProperties"] != false {
				t.Fatalf("expected the flat schema to stay closed, got %s", testCase.flatSchema)
			}
			actionProperty := mapFromAny(mapFromAny(flatDocument["properties"])["action"])
			for _, actionName := range []string{"reply", "fail"} {
				if !containsString(stringSliceFromAny(actionProperty["enum"]), actionName) {
					t.Fatalf("expected flat schema action enum to allow %q, got %+v", actionName, actionProperty)
				}
			}
			t.Logf("%s schema bytes: legacy root oneOf=%d, flat=%d", testCase.name, len(testCase.legacySchema), len(testCase.flatSchema))
			if len(testCase.flatSchema) >= len(testCase.legacySchema) {
				t.Fatalf("expected the flat %s schema (%d bytes) to be smaller than the legacy root oneOf schema (%d bytes)", testCase.name, len(testCase.flatSchema), len(testCase.legacySchema))
			}
		})
	}
}

func TestTerminalNoToolsSchemaAcceptsFinalReplyAndFailDocuments(t *testing.T) {
	failWithDebtDocument := `{"executionStateUpdate":null,"failureResolution":"failure_report","reason":"blocked by captcha","completionEvidenceIDs":[],"qualityReview":[],"hasRemainingWork":false,"message":"","goalStatus":"blocked","goalSatisfied":false,"action":"fail","final":false}`
	finishWithDebtDocument := `{"executionStateUpdate":null,"failureResolution":"no_tool_fallback","reason":"","completionEvidenceIDs":[],"qualityReview":[],"hasRemainingWork":false,"message":"done from context","goalStatus":"satisfied","goalSatisfied":true,"action":"reply","final":true}`

	assertDocumentValidatesAgainstSchema(t, terminalNoToolsActionSchema(), finishWithDebtDocument)
	assertDocumentValidatesAgainstSchema(t, terminalNoToolsActionSchema(), failWithDebtDocument)
}

func assertDocumentValidatesAgainstSchema(t *testing.T, schemaDocument string, instanceDocument string) {
	t.Helper()
	var compiledSchema jsonschema.Schema
	if errorValue := json.Unmarshal([]byte(schemaDocument), &compiledSchema); errorValue != nil {
		t.Fatalf("expected schema json: %v", errorValue)
	}
	resolvedSchema, errorValue := compiledSchema.Resolve(nil)
	if errorValue != nil {
		t.Fatalf("expected schema to resolve: %v", errorValue)
	}
	var instanceValue any
	if errorValue := json.Unmarshal([]byte(instanceDocument), &instanceValue); errorValue != nil {
		t.Fatalf("expected instance json: %v", errorValue)
	}
	if errorValue := resolvedSchema.Validate(instanceValue); errorValue != nil {
		t.Fatalf("expected instance to validate against schema: %v\ninstance: %s\nschema: %s", errorValue, instanceDocument, schemaDocument)
	}
}

func assertEveryObjectSchemaIsClosed(t *testing.T, schemaValue any) {
	t.Helper()
	switch typedValue := schemaValue.(type) {
	case []any:
		for _, item := range typedValue {
			assertEveryObjectSchemaIsClosed(t, item)
		}
	case map[string]any:
		if toolcontract.SchemaTypeIncludesObject(typedValue["type"]) && typedValue["additionalProperties"] != false {
			t.Fatalf("expected object schema to be explicitly closed: %+v", typedValue)
		}
		for _, child := range typedValue {
			assertEveryObjectSchemaIsClosed(t, child)
		}
	}
}

func TestAStrictActionSchemaRequiresEveryPropertyItDeclares(t *testing.T) {
	toolSet := newTestToolSet([]string{toolcontract.BashToolName})

	for _, allowQualityCriteria := range []bool{false, true} {
		for _, hasFailureDebt := range []bool{false, true} {
			tools := actionToolsForToolSet(t, toolSet, actionMenu{canReply: true, canFail: true, canSetQualityCriteria: allowQualityCriteria, hasFailureDebt: hasFailureDebt})
			for _, tool := range tools {
				missing := propertiesMissingFromRequired(t, string(tool.Function.Parameters))
				if len(missing) > 0 {
					t.Fatalf("a strict schema whose required list omits %v is rejected before the model ever sees it (tool=%s quality=%v debt=%v)", missing, tool.Function.Name, allowQualityCriteria, hasFailureDebt)
				}
			}
		}
	}
}

func propertiesMissingFromRequired(t *testing.T, document string) []string {
	t.Helper()
	var schema any
	if errorValue := json.Unmarshal([]byte(document), &schema); errorValue != nil {
		t.Fatalf("expected a decodable schema: %v", errorValue)
	}
	missing := []string{}
	collectPropertiesMissingFromRequired(schema, "", &missing)
	sort.Strings(missing)
	return missing
}

func collectPropertiesMissingFromRequired(node any, path string, missing *[]string) {
	object, isObject := node.(map[string]any)
	if !isObject {
		if list, isList := node.([]any); isList {
			for index, item := range list {
				collectPropertiesMissingFromRequired(item, path+"["+strconv.Itoa(index)+"]", missing)
			}
		}
		return
	}
	properties, hasProperties := object["properties"].(map[string]any)
	if hasProperties {
		required := map[string]bool{}
		for _, name := range asStrings(object["required"]) {
			required[name] = true
		}
		for name := range properties {
			if !required[name] {
				*missing = append(*missing, path+"."+name)
			}
		}
	}
	for key, value := range object {
		collectPropertiesMissingFromRequired(value, path+"."+key, missing)
	}
}

func asStrings(value any) []string {
	list, isList := value.([]any)
	if !isList {
		return nil
	}
	names := make([]string, 0, len(list))
	for _, item := range list {
		if name, isString := item.(string); isString {
			names = append(names, name)
		}
	}
	return names
}

func TestAFinishHasOnePlaceForTheReply(t *testing.T) {
	schemas := map[string]map[string]any{
		"reply":    replyActionSchema(false, toolcontract.ToolDefinition{}),
		"terminal": terminalActionUnifiedSchema(false),
	}
	for name, schema := range schemas {
		properties, isObject := schema["properties"].(map[string]any)
		if !isObject {
			t.Fatalf("expected the %s schema to declare properties, got %+v", name, schema)
		}
		if _, hasMessage := properties["message"]; !hasMessage {
			t.Fatalf("expected the %s schema to carry the reply in message", name)
		}
		for _, secondField := range []string{"replyParts", "completionSummary", "reply"} {
			if _, hasSecondField := properties[secondField]; hasSecondField {
				t.Fatalf("expected the %s schema to offer no %s beside message", name, secondField)
			}
		}
	}
}
