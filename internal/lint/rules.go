// Package lint applies static rules to the tools returned by tools/list.
// It does no I/O, so the same checks serve live runs and saved files.
package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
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
	Type       json.RawMessage            `json:"type"`
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
}

// Check runs every rule over tools and returns the findings in tool order.
func Check(tools []Tool) []Finding {
	var findings []Finding
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		findings = append(findings, checkName(tool)...)
		if seen[tool.Name] {
			findings = append(findings, errorFinding("duplicate-name", tool.Name,
				fmt.Sprintf("more than one tool is named %q", tool.Name)))
		}
		seen[tool.Name] = true
		findings = append(findings, checkSchema(tool)...)
	}
	return findings
}

func errorFinding(rule, tool, message string) Finding {
	return Finding{Level: LevelError, Rule: rule, Tool: tool, Message: message}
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
	for _, key := range schema.Required {
		if _, ok := schema.Properties[key]; !ok {
			findings = append(findings, errorFinding("required-unknown", tool.Name,
				fmt.Sprintf("required key %q is not in properties", key)))
		}
	}
	return findings
}
