// Package lint applies static rules to the tools returned by tools/list.
// It does no I/O.
package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	LevelError   = "error"
	LevelWarning = "warning"
)

// Tool is the part of a tools/list entry that the rules inspect.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Finding is one problem found in a tool.
type Finding struct {
	Level   string
	Rule    string
	Tool    string
	Message string
}

var validName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// objectSchema holds the root-level schema keywords the rules read. The
// remaining fields stay raw so a wrongly typed keyword is reported by the
// rule that owns it instead of failing the whole decode.
type objectSchema struct {
	Type       json.RawMessage `json:"type"`
	Properties json.RawMessage `json:"properties"`
	Required   json.RawMessage `json:"required"`
}

// Check runs every rule over tools and returns the findings sorted by tool
// name, then rule. Findings that tie keep the order in which they were found.
func Check(tools []Tool) []Finding {
	var findings []Finding
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		findings = append(findings, checkName(tool)...)
		if strings.TrimSpace(tool.Description) == "" {
			findings = append(findings, warningFinding("description-missing", tool.Name, "tool has no description"))
		}
		if seen[tool.Name] {
			findings = append(findings, errorFinding("duplicate-name", tool.Name,
				fmt.Sprintf("more than one tool is named %q", tool.Name)))
		}
		seen[tool.Name] = true
		findings = append(findings, checkSchema(tool)...)
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Tool != findings[j].Tool {
			return findings[i].Tool < findings[j].Tool
		}
		return findings[i].Rule < findings[j].Rule
	})
	return findings
}

func errorFinding(rule, tool, message string) Finding {
	return Finding{Level: LevelError, Rule: rule, Tool: tool, Message: message}
}

func warningFinding(rule, tool, message string) Finding {
	return Finding{Level: LevelWarning, Rule: rule, Tool: tool, Message: message}
}

// propertySchema holds the keywords of a top-level property that the warning
// rules read. Description stays raw so a non-string value does not discard
// the type and maxItems of the same property.
type propertySchema struct {
	Type        json.RawMessage `json:"type"`
	Description json.RawMessage `json:"description"`
	MaxItems    json.RawMessage `json:"maxItems"`
}

// isArrayType accepts both "array" and a type list such as ["array","null"].
func isArrayType(raw json.RawMessage) bool {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == "array"
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, name := range list {
			if name == "array" {
				return true
			}
		}
	}
	return false
}

// isAbsent treats an explicit null like a missing keyword.
func isAbsent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

func hasDescription(raw json.RawMessage) bool {
	var text string
	return json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != ""
}

func checkProperties(tool string, properties map[string]json.RawMessage) []Finding {
	// Map order is random; sorted keys keep the report stable between runs.
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)

	var findings []Finding
	for _, name := range names {
		// A property that is not an object (for example `true`) is treated
		// as an empty schema and reported as having no description.
		var prop propertySchema
		if err := json.Unmarshal(properties[name], &prop); err != nil {
			prop = propertySchema{}
		}
		if !hasDescription(prop.Description) {
			findings = append(findings, warningFinding("description-missing", tool,
				fmt.Sprintf("property %q has no description", name)))
		}
		if isArrayType(prop.Type) && isAbsent(prop.MaxItems) {
			findings = append(findings, warningFinding("array-unbounded", tool,
				fmt.Sprintf("array property %q has no maxItems", name)))
		}
	}
	return findings
}

func checkName(tool Tool) []Finding {
	if validName.MatchString(tool.Name) {
		return nil
	}
	return []Finding{errorFinding("name-invalid", tool.Name,
		fmt.Sprintf("name %q must match ^[a-zA-Z0-9_-]{1,64}$", tool.Name))}
}

func checkSchema(tool Tool) []Finding {
	raw := bytes.TrimSpace(tool.InputSchema)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return []Finding{errorFinding("schema-missing", tool.Name, "tool has no inputSchema")}
	}

	var schema objectSchema
	if err := json.Unmarshal(raw, &schema); err != nil {
		return []Finding{errorFinding("schema-root-type", tool.Name,
			fmt.Sprintf("inputSchema is not a valid object schema: %v", err))}
	}

	var findings []Finding
	if string(bytes.TrimSpace(schema.Type)) != `"object"` {
		got := "missing"
		if len(schema.Type) > 0 {
			got = string(bytes.TrimSpace(schema.Type))
		}
		findings = append(findings, errorFinding("schema-root-type", tool.Name,
			fmt.Sprintf(`root type must be "object", got %s`, got)))
	}
	var properties map[string]json.RawMessage
	propertiesValid := true
	if !isAbsent(schema.Properties) && json.Unmarshal(schema.Properties, &properties) != nil {
		propertiesValid = false
		findings = append(findings, errorFinding("schema-properties-type", tool.Name,
			"properties must be an object"))
	}
	var required []json.RawMessage
	if !isAbsent(schema.Required) && json.Unmarshal(schema.Required, &required) != nil {
		findings = append(findings, errorFinding("schema-required-type", tool.Name,
			"required must be an array"))
	}
	// Without a usable properties object every key would look unknown, which
	// would hide the real problem reported above.
	if !propertiesValid {
		return findings
	}
	for _, entry := range required {
		var key string
		if json.Unmarshal(entry, &key) != nil {
			continue
		}
		if _, ok := properties[key]; !ok {
			findings = append(findings, errorFinding("required-unknown", tool.Name,
				fmt.Sprintf("required key %q is not in properties", key)))
		}
	}
	return append(findings, checkProperties(tool.Name, properties)...)
}
