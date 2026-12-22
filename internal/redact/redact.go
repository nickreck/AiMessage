// Package redact is Guild's one redactor: it replaces secrets (keys, tokens, passwords, private
// keys) and contact details (email addresses, phone numbers) in text before the text is stored
// in memory or sent to the cloud.
package redact

import (
	"regexp"
	"strings"
)

type rule struct {
	name string
	re   *regexp.Regexp
	repl string
}

var secretRules = []rule{
	{"private_key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), "[REDACTED:private_key]"},
	{"aws_key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "[REDACTED:aws_key]"},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})`), "[REDACTED:github_token]"},
	{"slack_token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`), "[REDACTED:slack_token]"},
	{"api_key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`), "[REDACTED:api_key]"},
	{"google_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`), "[REDACTED:google_key]"},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,}`), "[REDACTED:jwt]"},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/\-]{16,}=*`), "Bearer [REDACTED]"},
	{"url_password", regexp.MustCompile(`(://[^/\s:@]+:)[^@\s/]+@`), "${1}[REDACTED]@"},
	{"assignment", regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|api[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|token)\b(\s*[:=]\s*)(["']?)[^\s,;"']{4,}`), "${1}${2}${3}[REDACTED]"},
}

var (
	email = rule{"email", regexp.MustCompile(`\b[\w.+-]+@[\w-]+(?:\.[\w-]+)+\b`), "[REDACTED:email]"}
	// phone matches a number with what is around it, so a clock time or a version is left alone;
	// only the number itself, its first group, is replaced.
	phone = regexp.MustCompile(`(?:^|[^\d:])((?:\+?1[\s.-]?)?\(?\d{3}\)?[\s.-]\d{3}[\s.-]\d{4})(?:$|[^\d:])`)
)

// Text replaces the secrets and contact details in s.
func Text(s string) string {
	out, _ := Counted(s)
	return out
}

// Counted is Text, and how many of each kind it replaced (keyed "aws_key", "email", "phone"...).
func Counted(s string) (string, map[string]int) {
	counts := map[string]int{}
	apply := func(r rule) {
		if n := len(r.re.FindAllStringIndex(s, -1)); n > 0 {
			counts[r.name] += n
			s = r.re.ReplaceAllString(s, r.repl)
		}
	}
	for _, r := range secretRules {
		apply(r)
	}
	apply(email)
	if m := phone.FindAllStringSubmatchIndex(s, -1); len(m) > 0 {
		var b strings.Builder
		last := 0
		for _, x := range m {
			b.WriteString(s[last:x[2]])
			b.WriteString("[REDACTED:phone]")
			last = x[3]
		}
		b.WriteString(s[last:])
		s = b.String()
		counts["phone"] += len(m)
	}
	return s, counts
}
