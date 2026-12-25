package agentcode

import (
	"strings"
	"unicode/utf8"
)

// mergeDiagnosticsWithProtected combines ordinary script/stderr logs with
// runtime-owned outcome evidence and runtime denial diagnostics inside
// maxExecuteDiagnostics. Protected diagnostics are never evicted by noisy logs.
func mergeDiagnosticsWithProtected(scriptLogs, stderrLogs []string, ev *outcomeEvidence, extraDenial string) []string {
	var logs []string
	var denial string
	for _, line := range scriptLogs {
		switch {
		case strings.HasPrefix(line, runtimeAccessDeniedPrefix):
			if denial == "" {
				denial = line
			}
		case IsOutcomeEvidenceDiagnostic(line):
			logs = append(logs, "log: "+line)
		default:
			logs = append(logs, line)
		}
	}
	for _, line := range stderrLogs {
		if IsOutcomeEvidenceDiagnostic(line) || strings.HasPrefix(line, runtimeAccessDeniedPrefix) {
			line = "stderr: " + line
		}
		logs = append(logs, line)
	}
	if denial == "" && strings.HasPrefix(extraDenial, runtimeAccessDeniedPrefix) {
		denial = extraDenial
	}

	var protected []string
	protectedBytes := 0
	if evLine := formatOutcomeEvidenceDiagnostic(sanitizeOutcomeEvidence(ev), maxOutcomeEvidenceBytes); evLine != "" {
		protected = append(protected, evLine)
		protectedBytes += len(evLine)
	}
	if denial != "" {
		denial = utf8Prefix(denial, maxExecuteDiagnostics)
		protected = append(protected, denial)
		protectedBytes += len(denial)
	}

	remaining := max(0, maxExecuteDiagnostics-protectedBytes)
	out := make([]string, 0, len(logs)+len(protected))
	for _, line := range logs {
		if remaining <= 0 {
			break
		}
		if len(line) > remaining {
			if line = utf8Prefix(line, remaining); line == "" {
				break
			}
		}
		out = append(out, line)
		remaining -= len(line)
	}
	out = append(out, protected...)
	if len(out) == 0 {
		return nil
	}
	return out
}

func protectedDiagnosticsOnly(diagnostics []string) []string {
	var out []string
	for _, line := range diagnostics {
		if IsOutcomeEvidenceDiagnostic(line) || strings.HasPrefix(line, runtimeAccessDeniedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

func utf8Prefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if limit <= 0 {
		return ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
