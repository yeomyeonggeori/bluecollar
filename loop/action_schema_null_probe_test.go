package loop

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestActionSchemaCarriesNoNullValues(t *testing.T) {
	for _, canAttachFiles := range []bool{false, true} {
		schema := actionToolsDocument(t, actionToolsForDefinitions(t, nil, actionMenu{canAttachFiles: canAttachFiles}))
		var document any
		if unmarshalError := json.Unmarshal([]byte(schema), &document); unmarshalError != nil {
			t.Fatalf("schema is not valid JSON: %v", unmarshalError)
		}
		for _, nullPath := range nullValuePaths(document, "$") {
			t.Errorf("attachments=%v: null value at %s", canAttachFiles, nullPath)
		}
	}
}

func nullValuePaths(node any, path string) []string {
	switch typedNode := node.(type) {
	case nil:
		return []string{path}
	case map[string]any:
		paths := []string{}
		for key, value := range typedNode {
			paths = append(paths, nullValuePaths(value, path+"."+key)...)
		}
		return paths
	case []any:
		paths := []string{}
		for index, value := range typedNode {
			paths = append(paths, nullValuePaths(value, fmt.Sprintf("%s[%d]", path, index))...)
		}
		return paths
	}
	return nil
}
