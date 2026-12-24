package vt

import "testing"

// writeCells stops at the last row that shows
// something. ReplayAll writes the scrollback with writeCells too, and
// then scrolls as many lines up as the scrollback holds, counting on
// every line of it having been written. Blank lines at the end of the
// scrollback, as a program's empty lines that scrolled away, are now not
// written, and the far end's history loses them: the holder hands a
// shell back after kakel -serve restarts or updates with its scrollback
// changed (hold/holder.go, hold/handover_unix.go).
func TestReplayAllKeepsBlankLinesAtTheEndOfTheScrollback(t *testing.T) {
	for name, out := range map[string]string{
		"fewer than a screen": "a\r\n\r\n\r\n1\r\n2\r\n3\r\n4\r\n5",
		"more than a screen":  "a\r\nb\r\nc\r\nd\r\ne\r\nf\r\n\r\n\r\n\r\n\r\n\r\n\r\n\r\n1\r\n2\r\n3\r\n4\r\n5",
	} {
		t.Run(name, func(t *testing.T) {
			src := New(20, 5, DefaultPalette(), 100, Callbacks{})
			_, _ = src.Write([]byte(out))
			want := history(src)
			seq, _ := src.ReplayAll()
			far := New(20, 5, DefaultPalette(), 100, Callbacks{})
			_, _ = far.Write([]byte(seq))
			if got := history(far); got != want {
				t.Fatalf("the far end's history is\n%q\nwhere the source's is\n%q", got, want)
			}
		})
	}
}
