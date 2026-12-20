// Package naming asks the cheapest Claude model for a short name for a
// commission or errand, made from the prompt it was started with.
package naming

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickreck/aimessage/internal/headless"
)

// CheapModel is the Claude alias used for names: the smallest, lowest priced model.
const CheapModel = "haiku"

// MaxRunes caps a name's length, so a model that ignores the brief cannot fill the sidebar.
const MaxRunes = 60

// promptRunes is how much of the prompt is sent: the start says what the work is.
const promptRunes = 2000

// Brief is the instruction sent with the prompt.
func Brief(prompt string) string {
	return "Name this piece of software work for a list of jobs. Reply with the name only: 2 to 6 words, " +
		"sentence case, no quotes, no trailing full stop, no markdown. Describe what the work does, not who asked.\n\n" +
		"The request:\n" + clip(strings.TrimSpace(prompt), promptRunes)
}

// Clean turns the model's reply into a name: its first non-empty line, without quotes, markdown,
// a "Name:" label or a trailing full stop, capped at MaxRunes. It is "" when nothing usable is left.
func Clean(out string) string {
	line := ""
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			line = l
			break
		}
	}
	line = strings.TrimLeft(line, "#*-> ")
	if i := strings.Index(line, ":"); i > 0 && strings.EqualFold(strings.TrimSpace(line[:i]), "name") {
		line = line[i+1:]
	}
	line = strings.Trim(strings.TrimSpace(line), "\"'`*_“”‘’")
	line = strings.TrimRight(line, ". ")
	line = strings.Join(strings.Fields(line), " ")
	if utf8.RuneCountInString(line) > MaxRunes {
		line = strings.TrimSpace(clip(line, MaxRunes))
	}
	return line
}

// Name asks claudeBin's cheapest model to name the work described by prompt. It is "" when
// Claude is missing, fails, or gives nothing usable, so the caller keeps the name it has.
func Name(claudeBin, prompt string, timeout time.Duration) string {
	if claudeBin == "" || strings.TrimSpace(prompt) == "" {
		return ""
	}
	out, err := headless.RunModel("claude", claudeBin, CheapModel, Brief(prompt), timeout)
	if err != nil {
		return ""
	}
	return Clean(out)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
