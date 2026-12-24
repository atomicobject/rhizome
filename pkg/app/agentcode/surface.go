// Package agentcode discovers and executes cataloged agent operations through
// a bounded JavaScript client and persistent stdio service.
package agentcode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
)

const (
	// FormatVersion governs the compact startup catalog. Describe has a separate
	// version because its batch metadata is deliberately excluded from startup.
	FormatVersion         = "1"
	DescribeFormatVersion = "2"
	GeneratorVersion      = "4"
)

type OperationIndex struct {
	Name    string   `json:"name"`
	Method  string   `json:"method"`
	Summary string   `json:"summary"`
	Effects []string `json:"effects"`
}

type SurfaceResponse struct {
	FormatVersion string           `json:"formatVersion"`
	VersionHash   string           `json:"versionHash"`
	About         string           `json:"about,omitempty"`
	Operations    []OperationIndex `json:"operations"`
	Examples      []string         `json:"examples"`
}

// ForTopic narrows the inventory while retaining the full catalog version. Only
// point at describe: a matching operation may have effects or require trust.
func (s SurfaceResponse) ForTopic(text string) (SurfaceResponse, error) {
	terms := strings.Fields(strings.ToLower(text))
	for i, term := range terms {
		terms[i] = strings.ReplaceAll(strings.TrimPrefix(term, "rzm."), "-", "_")
	}
	topic := strings.Join(terms, " ")
	if strings.TrimSpace(topic) == "" {
		return SurfaceResponse{}, fmt.Errorf("--about requires a search term")
	}
	matches := make([]OperationIndex, 0)
	example := ""
operations:
	for _, op := range s.Operations {
		haystack := strings.ToLower(op.Name + " " + op.Method + " " + op.Summary + " " + strings.Join(op.Effects, " "))
		haystack = strings.ReplaceAll(haystack, "-", "_")
		for _, word := range terms {
			if !strings.Contains(haystack, word) {
				continue operations
			}
		}
		matches = append(matches, op)
		if example == "" || strings.EqualFold(topic, op.Name) || strings.EqualFold(topic, op.Method) {
			example = op.Method
		}
	}
	s.About, s.Operations = strings.TrimSpace(text), matches
	s.Examples = []string{"rzm agent code surface"}
	if example != "" {
		s.Examples = []string{"rzm agent code describe --schema input --operation " + example}
	}
	return s, nil
}

type OperationDescription struct {
	Name           string          `json:"name"`
	Method         string          `json:"method"`
	AgentCommand   string          `json:"agentCommand"`
	Summary        string          `json:"summary"`
	Effects        []string        `json:"effects"`
	InputSchema    json.RawMessage `json:"inputSchema,omitempty"`
	OutputSchema   json.RawMessage `json:"outputSchema,omitempty"`
	Example        map[string]any  `json:"example"`
	Interpretation []string        `json:"interpretation"`
}

type DescribeResponse struct {
	FormatVersion   string                 `json:"formatVersion"`
	ContractHash    string                 `json:"contractHash"`
	Invocation      InvocationMetadata     `json:"invocation"`
	Outcome         OutcomeMetadata        `json:"outcome"`
	Selected        []string               `json:"selected"`
	Operations      []OperationDescription `json:"operations"`
	SchemaSelection string                 `json:"schemaSelection,omitempty"`
}

// SelectSchemas projects discovery without changing the full selected-contract
// hash used by generated clients. Invocation and outcome guidance remain intact.
func (r DescribeResponse) SelectSchemas(selection string) (DescribeResponse, error) {
	switch selection {
	case "", "both":
		return r, nil
	case "input", "output":
	default:
		return DescribeResponse{}, fmt.Errorf("schema selection must be input, output, or both")
	}
	r.SchemaSelection = selection
	r.Operations = append([]OperationDescription(nil), r.Operations...)
	for i := range r.Operations {
		if selection == "input" {
			r.Operations[i].OutputSchema = nil
		} else {
			r.Operations[i].InputSchema = nil
		}
	}
	return r, nil
}

func Surface() SurfaceResponse {
	response, err := Describe(supportedOperationNames())
	if err != nil {
		panic(err)
	}
	operations := make([]OperationIndex, len(response.Operations))
	for i, operation := range response.Operations {
		operations[i] = OperationIndex{Name: operation.Name, Method: operation.Method, Summary: operation.Summary, Effects: operation.Effects}
	}
	return SurfaceResponse{
		FormatVersion: FormatVersion,
		VersionHash:   response.ContractHash,
		Operations:    operations,
		Examples: []string{
			"rzm agent code describe --operation file_context --operation files",
			`rzm agent code execute --code 'return await rzm.files({inputs: ["README.md"]});'`,
		},
	}
}

func supportedOperationNames() []string {
	return agentapi.CodeOperationNames()
}

func Describe(selected []string) (DescribeResponse, error) {
	names, err := normalizeSelection(selected)
	if err != nil {
		return DescribeResponse{}, err
	}
	operations := make([]OperationDescription, 0, len(names))
	for _, name := range names {
		descriptor, ok := agentapi.CodeOperationDescriptor(name)
		if !ok {
			return DescribeResponse{}, fmt.Errorf("unsupported code operation %q", name)
		}
		// CodeOperationDescriptor already returns a deep copy.
		contract := descriptor.CodeContract
		operations = append(operations, OperationDescription{
			Name: name, Method: camelCase(name), AgentCommand: descriptor.AgentCommand, Summary: contract.Summary,
			Effects: contract.Effects, InputSchema: contract.InputSchema,
			OutputSchema: contract.OutputSchema, Example: contract.Example,
			Interpretation: contract.Interpretation,
		})
	}
	response := DescribeResponse{
		FormatVersion: DescribeFormatVersion,
		Invocation:    codeInvocationMetadata(),
		Outcome:       codeOutcomeMetadata(),
		Selected:      names,
		Operations:    operations,
	}
	response.ContractHash, err = descriptionHash(response)
	return response, err
}

func normalizeSelection(selected []string) ([]string, error) {
	if len(selected) == 0 {
		return nil, fmt.Errorf("at least one --operation is required")
	}
	seen := make(map[string]struct{}, len(selected))
	names := append([]string(nil), selected...)
	aliases := make(map[string]string)
	for _, name := range supportedOperationNames() {
		aliases[name] = name
		aliases[camelCase(name)] = name
	}
	for i, input := range names {
		name := strings.TrimSpace(input)
		if name == "" {
			return nil, fmt.Errorf("operation name must not be empty")
		}
		canonical, ok := aliases[name]
		if !ok {
			// A CLI spelling or a qualified JS call is a useful hint, never
			// an alias for selection or dispatch.
			guess := strings.ReplaceAll(strings.TrimPrefix(name, "rzm."), "-", "_")
			if match, found := aliases[guess]; found {
				return nil, fmt.Errorf("unsupported code operation %q. Try rzm agent code describe --operation %s", name, camelCase(match))
			}
			return nil, fmt.Errorf("unsupported code operation %q. Use rzm agent code surface to list operation names and methods", name)
		}
		name = canonical
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("duplicate code operation %q", name)
		}
		seen[name] = struct{}{}
		names[i] = name
	}
	sort.Strings(names)
	return names, nil
}

func descriptionHash(response DescribeResponse) (string, error) {
	response.ContractHash = ""
	payload, err := json.Marshal(response)
	if err != nil {
		return "", fmt.Errorf("marshal code operation contracts: %w", err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}
