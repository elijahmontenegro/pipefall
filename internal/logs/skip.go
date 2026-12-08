package logs

import "github.com/elijahmontenegro/pipefall/internal/ordered"

// skipTags mark a user message that is the CLI's own: a local command, its
// name, its message, its output.
var skipTags = []string{"<local-command-caveat>", "<command-name>", "<command-message>", "<local-command-stdout>"}

// SkipUserMessage reports whether the transcript leaves a user's message
// out by its content: a text of it is a compaction summary, or holds one of
// the CLI's command tags in any case. Text that is not a string counts as
// empty.
func SkipUserMessage(content ordered.Value) bool {
	var texts []string
	switch content.Kind {
	case ordered.String:
		texts = []string{content.Text}
	case ordered.Array:
		for _, b := range content.Arr {
			if b.Kind == ordered.Object && b.Get("type").Str() == "text" {
				texts = append(texts, b.Get("text").Str())
			}
		}
	}
	for _, t := range texts {
		if IsCompactionSummary(t) {
			return true
		}
		for _, tag := range skipTags {
			if indexFold(t, tag) >= 0 {
				return true
			}
		}
	}
	return false
}
