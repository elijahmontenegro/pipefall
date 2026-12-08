package logs

import (
	"testing"

	"github.com/elijahmontenegro/pipefall/internal/ordered"
)

func TestSkipUserMessage(t *testing.T) {
	for in, want := range map[string]bool{
		`"<Command-Name>/clear</Command-Name>"`:                                                 true,
		`"  THIS SESSION IS BEING CONTINUED from a previous conversation"`:                      true,
		`"here is what happened: this session is being continued from a previous conversation"`: false,
		`"ordinary"`: false,
		`[{"type":"text","text":"a"},{"type":"text","text":"<local-command-stdout>x"}]`:  true,
		`[{"type":"tool_result","content":"<command-name>"},{"type":"text","text":"a"}]`: false,
		`[{"type":"text","text":5},{"type":"text"},"<command-message>"]`:                 false,
		`{"text":"<command-name>"}`: false,
		`[{"type":"text","text":"x <local-command-caveat> y"},{"type":"text","text":"<command-message>"}]`: true,
	} {
		v, err := ordered.Decode([]byte(in))
		if err != nil {
			t.Fatal(err)
		}
		if got := SkipUserMessage(v); got != want {
			t.Errorf("SkipUserMessage(%s) = %v", in, got)
		}
	}
}
