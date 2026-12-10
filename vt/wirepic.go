package vt

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/marrasen/kakel/grid"
)

// WirePicBudget is how many bytes of image one repaint carries.
//
// A pane may hold sixty-four images of sixteen megabytes each, and a
// whole screen is sent every time a window starts watching. The
// images past the budget are left out, and the watcher sees the text
// with a gap where they were.
const WirePicBudget = 4 << 20

// setWirePic takes OSC 1338, which is how one kakel window hands a
// image to another along with the screen it is on.
//
// "clear" forgets the images the pane is holding.
// "place;row;col;cols;rows;<base64>" puts one at a row of the screen
// and leaves the cursor alone: a screen sent over the wire is an image
// of a terminal, and the cursor in it is put where the program left it
// once everything else has been drawn.
//
// Only inline images ever come this way, so the same caps apply as to
// the sequence a program sends: the same decoder, the same size limit
// and the same count.
//
// "last;rune" says which character REP repeats, as the number it is: a
// screen drawn from a Replay would otherwise repeat the last one drawn.
//
// "wraps;rows" says which rows of the screen run on to the next, as
// their numbers with commas between, and that the others do not. Drawn
// from a Replay, a row would otherwise lose it where a cell is written
// again to leave a cursor owing its wrap, and the bottom row never has
// it: running it on would scroll the screen.
func (t *Terminal) setWirePic(params [][]byte) {
	if len(params) < 2 {
		return
	}
	switch string(params[1]) {
	case "clear":
		clear(t.images)
		t.images = t.images[:0]
	case "place":
		t.placeWirePic(params)
	case "wraps":
		t.setWraps(params[2:])
	case "last":
		if n, ok := wireNum(params[len(params)-1]); ok && (n == 0 || utf8.ValidRune(rune(n)) && grid.RuneWidth(rune(n)) > 0) {
			t.lastRune = rune(n)
		}
	}
}

// setWraps marks the rows named as running on to the next, and every
// other row of the screen as ending where it ends.
func (t *Terminal) setWraps(params [][]byte) {
	on := make([]bool, t.scr.rows)
	if len(params) > 0 && len(params[0]) > 0 {
		for _, f := range bytes.Split(params[0], []byte(",")) {
			if y, ok := wireNum(f); ok && y >= 0 && y < len(on) {
				on[y] = true
			}
		}
	}
	for y, ran := range on {
		if l := t.scr.line(y); len(l) > 0 {
			l[len(l)-1].Wrapped = ran
		}
	}
}

// writeWraps says which rows of g run on to the next, for the far end
// to mark them so, whatever its drawing of g left there.
func writeWraps(b *strings.Builder, g *grid.Grid) {
	cols, rows := g.Size()
	b.WriteString("\x1b]1338;wraps;")
	first := true
	for y := range rows {
		if cols > 0 && g.At(cols-1, y).Wrapped {
			if !first {
				b.WriteByte(',')
			}
			fmt.Fprint(b, y)
			first = false
		}
	}
	b.WriteString("\x07")
}

// placeWirePic puts one image at the row the sender said it was on.
func (t *Terminal) placeWirePic(params [][]byte) {
	if len(params) < 7 {
		return
	}
	row, ok := wireNum(params[2])
	col, ok2 := wireNum(params[3])
	cols, ok3 := wireNum(params[4])
	rows, ok4 := wireNum(params[5])
	if !ok || !ok2 || !ok3 || !ok4 {
		return
	}
	if col < 0 || cols <= 0 || rows <= 0 {
		return
	}
	// The row is turned back into a line number here, so the image
	// keeps its place as the screen scrolls on from what was sent. A
	// row above the top of history names no line.
	line := int64(t.scr.gone) + int64(row)
	if line < 0 {
		return
	}
	img, raw, why := decodeImage(string(params[6]), t.takesImage)
	if why != "" {
		return
	}
	t.holdImage(Image{
		Wire: true,
		Line: uint64(line),
		Col:  min(col, max(t.scr.cols-1, 0)),
		Cols: min(cols, t.scr.cols),
		Rows: min(rows, t.scr.rows),
		Img:  img,
		Raw:  raw,
	})
}

// wireNum reads one whole number off the wire.
func wireNum(b []byte) (int, bool) {
	n, err := strconv.Atoi(string(b))
	return n, err == nil
}

// writeImages writes the images on a screen, after saying to forget
// whatever images the far end was holding.
//
// The clear goes out even when there are none: a repaint replaces the
// screen, and an image from the screen before it would otherwise sit
// on a line that now says something else.
func writeImages(b *strings.Builder, placed []Placement) {
	b.WriteString("\x1b]1338;clear\x07")
	left := WirePicBudget
	for _, at := range placed {
		if len(at.Raw) == 0 || len(at.Raw) > left {
			continue
		}
		left -= len(at.Raw)
		fmt.Fprintf(b, "\x1b]1338;place;%d;%d;%d;%d;%s\x07",
			at.Top, at.Col, at.Cols, at.Rows,
			base64.StdEncoding.EncodeToString(at.Raw))
	}
}
