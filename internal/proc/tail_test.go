package proc

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTailBufferTruncationKeepsValidUTF8(t *testing.T) {
	tail := &tailBuffer{max: StderrLines}
	// "é" is two bytes, so a 4096-byte cut can land inside a character.
	long := "x" + strings.Repeat("é", maxLineBytes) + "\n"
	tail.Write([]byte(long))
	for _, line := range tail.lines() {
		if !utf8.ValidString(line) {
			t.Fatalf("truncated line is not valid UTF-8 (len %d)", len(line))
		}
	}
}

func TestTailBufferJoinsLinesSplitAcrossWrites(t *testing.T) {
	tail := &tailBuffer{max: StderrLines}
	for _, chunk := range []string{"par", "tial\r", "\nnext", "\n\n", "last"} {
		tail.Write([]byte(chunk))
	}
	got := fmt.Sprintf("%q", tail.lines())
	want := `["partial" "next" "" "last"]`
	if got != want {
		t.Errorf("lines = %s, want %s", got, want)
	}
}

func TestTailBufferBoundaryAtExactlyMaxLines(t *testing.T) {
	tail := &tailBuffer{max: StderrLines}
	for i := 1; i <= StderrLines; i++ {
		fmt.Fprintf(tail, "l%d\n", i)
	}
	got := tail.lines()
	if len(got) != StderrLines || got[0] != "l1" {
		t.Fatalf("at max: %d lines, first %q", len(got), got[0])
	}
	fmt.Fprint(tail, "l21\n")
	got = tail.lines()
	if len(got) != StderrLines || got[0] != "l2" || got[len(got)-1] != "l21" {
		t.Errorf("past max: %d lines, first %q last %q", len(got), got[0], got[len(got)-1])
	}
}

func TestTailBufferEmptyWriteYieldsNoLines(t *testing.T) {
	tail := &tailBuffer{max: StderrLines}
	tail.Write(nil)
	if got := tail.lines(); len(got) != 0 {
		t.Errorf("lines = %q, want none", got)
	}
}
