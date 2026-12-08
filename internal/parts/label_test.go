package parts

import "testing"

func TestARestoreIsReadByItsLabels(t *testing.T) {
	for _, c := range []struct {
		text string
		want Restored
		ok   bool
	}{
		{RestoreLabel(1, 3) + "\n# Context for continuing this work", Restored{Part: 1, Total: 3}, true},
		{RestoreLabel(3, 3) + " [Parts 2 to 5 did not fit]\nmore", Restored{Part: 3, Total: 3}, true},
		{RestoreLabel(12, 64), Restored{Part: 12, Total: 64}, true},
		{RestoreLate + " It is still being rendered.", Restored{Late: true}, true},
		{RestoreFailed + " The reason is in errors.log.", Restored{Failed: true}, true},
		// Not a restore: another hook's label, a quote further in, a label
		// whose numbers make no sense, or one the restore never writes.
		{Label(1, 3) + "\n# Context for continuing this work", Restored{}, false},
		{"it said " + RestoreLabel(1, 1), Restored{}, false},
		{RestorePrefix + ": part 0 of 3]", Restored{}, false},
		{RestorePrefix + ": part 4 of 3]", Restored{}, false},
		{RestorePrefix + ": part 01 of 3]", Restored{}, false},
		{RestorePrefix + ": part 1 of 3", Restored{}, false},
		{RestorePrefix + ": something else]", Restored{}, false},
		{RestorePrefix + "]", Restored{}, false},
		{"", Restored{}, false},
	} {
		got, ok := ReadRestore(c.text)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: %+v %v", c.text, got, ok)
		}
	}
}
