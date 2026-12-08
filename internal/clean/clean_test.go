package clean

import (
	"fmt"
	"strings"
	"testing"
)

func TestUnwrapTakesEnvelopesOffAndKeepsWhatTheyHold(t *testing.T) {
	for _, c := range []struct{ in, want, why string }{
		{"<task id=\"1\">\nbody\n</task>  \nafter", "\nbody\n\nafter", "an envelope owns its lines"},
		{"say <b>bold</b>\n", "say <b>bold</b>\n", "a tag inside a line is the writer's"},
		{"<b>\nx\n</b> and more", "<b>\nx\n</b> and more", "a close tag must end its line"},
		{"<a>\r\nx\r\n</a>\r\n", "<a>\r\nx\r\n</a>\r\n", "a close tag before a carriage return does not end its line"},
		{"<Up>\nx\n</Up>", "<Up>\nx\n</Up>", "a name is lower case"},
		{"```\n<inner>\n```\n</inner>", "```\n<inner>\n```\n</inner>", "an open tag inside a fence is code"},
		{"<outer>\n```\n<outer>\n```\n</outer>", "\n```\n\n```\n", "once a name is an envelope, its tags go inside fences too"},
		{"<a\n>\nx\n</a>", "\nx\n", "white space after the name may be a line end"},
		{"<d " + strings.Repeat("z", 400) + ">\n</d>", "\n", "400 characters of attributes"},
		{"<e " + strings.Repeat("z", 401) + ">\n</e>", "<e " + strings.Repeat("z", 401) + ">\n</e>", "401 are too many"},
		{"<a><b>\nbody\n</b></a>\n<b>\n</b>\n<a>\n</a>", "\nbody\n\n\n\n\n", "names go in the order first seen"},
		{"no angle brackets", "no angle brackets", "nothing to do"},
	} {
		if got := Unwrap(c.in); got != c.want {
			t.Errorf("%s: Unwrap(%q) = %q, want %q", c.why, c.in, got, c.want)
		}
	}
}

func TestTagsDropTheCLIsOwnAndLabelFiles(t *testing.T) {
	for _, c := range []struct{ in, want, why string }{
		{"<system-reminder>Instruction files were re-read</system-reminder>", "", "a block that is all reminder leaves nothing"},
		{"before <system-reminder>x\ny</system-reminder>  \n after", "before after", "a reminder goes with the white space after it"},
		{"open <system-reminder>never closed", "open <system-reminder>never closed", "an unclosed reminder stays"},
		{"<bash-input>ls</bash-input><bash-stdout>out</bash-stdout></nope>", "lsout</nope>", "inline tags go, what they hold stays"},
		{"<attachment name=\"notes.txt\">" + strings.Repeat("\U000000e9", 1234) + "</attachment> rest", "[attachment: notes.txt, 1,234 bytes] rest", "a file attached inline is labelled, counted in characters"},
	} {
		if got := Tags(c.in); got != c.want {
			t.Errorf("%s: Tags(%q) = %q, want %q", c.why, c.in, got, c.want)
		}
	}
}

func TestLabelAttachmentsReadsTheFirstNameInTheTag(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"<attachment id=1 filename=\"x\" name='b>c\" extra>body</attachment>", "[attachment: b>c, 4 bytes]"},
		{"<attachments name=\"x\">no</attachment>", "<attachments name=\"x\">no</attachment>"},
		{"<attachment name=\"\">x</attachment>", "<attachment name=\"\">x</attachment>"},
		{"<attachment name=\"open\">x", "<attachment name=\"open\">x"},
		{"<attachment a=1 >name=\"no\">b</attachment>", "<attachment a=1 >name=\"no\">b</attachment>"},
	} {
		if got := LabelAttachments(c.in); got != c.want {
			t.Errorf("LabelAttachments(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRepairUndoesTheDamage(t *testing.T) {
	prose := strings.Repeat("plain prose sits here ", 3)
	for _, c := range []struct{ in, want, why string }{
		{"\x1b[31mred\x1b[0m \x1b[?25l", "red ", "colour and cursor sequences go"},
		{"\x1b]0;title\x07a \x1b]8;;x\x1b\\b", "a b", "a title and a link go"},
		{"\x1b]bad\x1bz \x1bM \x1b(B", "badz  (B", "a broken command loses its opening, two-character escapes go, and stray escapes outside prose go"},
		{"it\U000000e2\U000020ac\U00002122s caf\U000000c3\U000000a9", "it\U00002019s caf\U000000e9", "UTF-8 read as cp1252 is read again"},
		{"\x00\x01\x02\x03\x04\x05\x06 out", "[7 bytes of binary output] out", "a run of binary is said to be there"},
		{prose + "\x14" + prose, prose + "\U00002014" + prose, "a dash cut to its low byte comes back in prose"},
		{"\x14", "", "with nothing around it, a control character goes"},
		{"x\x12\x13\x14\x15\x16", "x", "a crowd of them is no prose"},
		{"a\tb\r\nc", "a\tb\r\nc", "tabs and line ends are text"},
	} {
		if got := Repair(c.in); got != c.want {
			t.Errorf("%s: Repair(%q) = %q, want %q", c.why, c.in, got, c.want)
		}
	}
}

func lines(n int) string {
	var l []string
	for i := 0; i < n; i++ {
		l = append(l, fmt.Sprintf("print(%d)", i))
	}
	return strings.Join(l, "\n")
}

func TestEmbeddedKeepsTheInvocation(t *testing.T) {
	for _, c := range []struct{ in, want, why string }{
		{"cat > f.py <<'EOF'\n" + lines(10) + "\nEOF\necho done", "cat > f.py  " + Ellipsis + "\necho done", "a heredoc's delimiters go with its body"},
		{"cat <<EOF\n" + lines(9) + "\nEOF", "cat <<EOF\n" + lines(9) + "\nEOF", "under ten lines it stays"},
		{"x <<-  \"END\"\t\n" + lines(12) + "\n\t END\nthen", "x  " + Ellipsis + "\nthen", "an indented, quoted delimiter"},
		{"x <<EOF\n" + lines(12) + "\nno end", "x <<EOF\n" + lines(12) + "\nno end", "a heredoc never closed stays"},
		{"py -c \"" + lines(10) + "\" && echo", "py -c " + Ellipsis + " && echo", "a quoted program loses its quotes too"},
		{"git commit -m \"subject\n\n" + lines(8) + "\"", "git commit -m " + Ellipsis, "any short option's quoted body"},
		{"x --message \"" + lines(12) + "\"", "x --message \"" + lines(12) + "\"", "a long option is not one"},
		{"x -c \"one line\"", "x -c \"one line\"", "a body on one line stays"},
	} {
		if got := Embedded(c.in); got != c.want {
			t.Errorf("%s: Embedded(%q) = %q, want %q", c.why, c.in, got, c.want)
		}
	}
}
