package tuidrive

import (
	"strings"
	"testing"
)

// The screen is read as a terminal shows it: a cell Windows' pseudo
// console skips because it holds the same letter ("Settin\x1b[1Cs") is
// still that letter, and a figure redrawn in place reads as redrawn, where
// the stream had both ("10% used" then "2").
func TestGridDrawsInPlace(t *testing.T) {
	g := NewGrid(200, 50)
	g.Draw([]byte("\x1b[10;3HSettings  Status\x1b[12;3HCurrent session \x1b[38;2;1;2;3m██\x1b[m 10% used"))
	g.Draw([]byte("\x1b[10;3HSettin\x1b[1Cs\x1b[m  Status"))
	g.Draw([]byte("\x1b[12;23H2"))
	// an escape and a character cut off between two reads
	g.Draw([]byte("\x1b[13;3HResets 7pm \x1b[3"))
	g.Draw([]byte("8;2;1;2;3m(Asia/Shanghai) \xe2\x96"))
	g.Draw([]byte("\x88"))
	text := g.Text()
	for _, want := range []string{"\n  Settings  Status\n", "\n  Current session ██ 12% used\n", "\n  Resets 7pm (Asia/Shanghai) █\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("screen lacks %q:\n%s", want, text)
		}
	}
	// erased: to the end of the line, characters (ECH), the screen
	g.Draw([]byte("\x1b[12;19H\x1b[K\x1b[10;3H\x1b[3X"))
	if text := g.Text(); !strings.Contains(text, "\n  Current session\n") || !strings.Contains(text, "\n     tings  Status\n") {
		t.Fatalf("erased:\n%s", text)
	}
	g.Draw([]byte("\x1b[2J"))
	if strings.TrimSpace(g.Text()) != "" {
		t.Fatalf("cleared:\n%s", g.Text())
	}
}

// #9557: a differential redraw scrolls the wrapped answer up one row.
// The line feed is at the bottom margin, not the bottom of the terminal.
func TestGridScrollWrappedReply(t *testing.T) {
	line := strings.Repeat("答", 100)
	first := "\x1b[45;1Habove\x1b[46;1H⣾ esc to cancel…\x1b[47;1H" + line + "末\x1b[49;1H? for shortcuts\x1b[50;1Hbelow"
	last := "\x1b[46;49r\x1b[49;1H\n\x1b[1;50r\x1b[49;1H>"
	for _, split := range []bool{false, true} {
		term := New()
		for _, frame := range []string{first, last} {
			if split {
				for _, b := range []byte(frame) {
					term.Feed([]byte{b})
				}
			} else {
				term.Feed([]byte(frame))
			}
		}
		want := strings.Repeat("\n", 44) + "above\n" + line + "\n末\n? for shortcuts\n>\nbelow"
		if got := term.Now(); got != want {
			t.Errorf("split %t: cancel=%t shortcuts=%t, screen after scroll: %q", split,
				strings.Contains(got, "esc to cancel"), strings.Contains(got, "? for shortcuts"), strings.TrimSpace(got))
		}
	}
}

func TestGridScrollRegion(t *testing.T) {
	const rows = "a\r\nb\r\nc\r\nd\r\ne\x1b[2;4r"
	for _, tc := range []struct{ op, want string }{
		{"\x1b[3;2H\x1b[L!", "a\nb\n!\nc\ne"},
		{"\x1b[3;2H\x1b[M!", "a\nb\n!\n\ne"},
		{"\x1b[2S", "a\nd\n\n\ne"},
		{"\x1b[2T", "a\n\n\nb\ne"},
		{"\x1b[2;1H\x1bM", "a\n\nb\nc\ne"},
		{"\x1b[5;1H\n\x1b[M", "a\nb\nc\nd\ne"},
		{"\x1b[3;1H\x1b[999L", "a\nb\n\n\ne"},
		{"\x1b[4;2r\x1b[S", "a\nc\nd\n\ne"},
		{"\x1b[4;1H\x1bD!", "a\nc\nd\n!\ne"},
		{"\x1b[4;2H\x1bE!", "a\nc\nd\n!\ne"},
		{"\x1b[4;1H甲乙丙丁!", "a\nc\n甲乙丙丁\n!\ne"},
		{"\x1b[?2S\x1b[1;2;3;4;5T\x1b[!r\x1b[S", "a\nc\nd\n\ne"},
		{"\x1b[0;0r!", "!\nb\nc\nd\ne"},
		{"\x1b[r\x1b[5;1H\n", "b\nc\nd\ne\n"},
	} {
		g := NewGrid(8, 5)
		g.Draw([]byte(rows + tc.op))
		if got := g.Text(); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.op, got, tc.want)
		}
	}
}
