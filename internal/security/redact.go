package security

import "regexp"

var secretPatterns = []*regexp.Regexp{
	// key = value assignments for the usual suspects.
	regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password|passwd|authorization)\b(\s*[:=]\s*)("[^"]*"|'[^']*'|\S+)`),
	// --flag value forms (space-separated): --token abc123
	regexp.MustCompile(`(?i)(--?[a-z0-9_-]*(?:token|secret|password|passwd|api[_-]?key|authorization)[a-z0-9_-]*\s+)(\S+)`),
	// Bearer tokens.
	regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._\-+/=]{8,}`),
	// OpenAI-style keys (sk-...) and GitHub tokens.
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{8,}\b`),
	regexp.MustCompile(`\b(gh[posru]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`),
}

const redacted = "[REDACTED]"

// RedactSecrets replaces likely secret material in s with [REDACTED].
//
// This is a best-effort scrub for logs/events/tool output bound for a model
// context. It is deliberately aggressive: false positives cost a little
// debugging convenience, false negatives cost credentials.
func RedactSecrets(s string) string {
	out := secretPatterns[0].ReplaceAllString(s, "${1}${2}"+redacted)
	for _, re := range secretPatterns[1:] {
		if re.NumSubexp() >= 1 {
			out = re.ReplaceAllString(out, "${1}"+redacted)
		} else {
			out = re.ReplaceAllString(out, redacted)
		}
	}
	return out
}
