package ui

import (
	"errors"
	"image/color"
	"strings"
	"testing"

	"github.com/marrasen/kakel/grid"
	"github.com/marrasen/kakel/input"
)

// formStyled returns colours a test can tell apart from a blank cell.
func formStyled() FormStyle {
	return FormStyle{
		FG: fg, BG: bg,
		TitleFG: fg, LabelFG: fg, HintFG: fg,
		FieldFG: fg, FieldBG: bg,
		FocusFG: fg, FocusBG: bg,
		ButtonFG: fg, ButtonBG: bg,
		ActiveFG: bg, ActiveBG: fg,
		ErrorFG: fg,
	}
}

// newTestForm returns a form with two fields and two buttons, and counts
// how often it asked to be closed and how often each button ran.
type testForm struct {
	form   *Form
	closed int
	ran    []string
	fail   error
}

func newTestForm(t *testing.T) *testForm {
	t.Helper()
	tf := &testForm{}
	f := NewForm("Connect to a server", func() { tf.closed++ })
	f.Style = formStyled()
	f.AddField("Host", nil)
	f.AddField("User", nil)
	f.AddButton(Button{Title: "Connect", Do: func() error {
		tf.ran = append(tf.ran, "connect")
		return tf.fail
	}})
	f.AddButton(Button{Title: "Cancel", Do: func() error {
		tf.ran = append(tf.ran, "cancel")
		return nil
	}})
	f.Layout(Size{Cols: 60, Rows: 24})
	// The modal stack focuses a dialog when it pushes it, and the form
	// passes that on to its first field.
	f.SetFocus(true)
	tf.form = f
	return tf
}

// drawForm paints a form onto a see-through grid, the way its own layer
// is made.
func drawForm(f *Form, cols, rows int) *grid.Grid {
	g := grid.New(cols, rows, color.RGBA{}, color.RGBA{})
	f.Layout(Size{Cols: cols, Rows: rows})
	f.Draw(g.View())
	return g
}

// gridText reads a whole grid back as one string, for asking whether
// something was drawn at all.
func gridText(g *grid.Grid) string {
	_, rows := g.Size()
	var b strings.Builder
	for y := range rows {
		b.WriteString(rowOf(g, y))
		b.WriteByte('\n')
	}
	return b.String()
}

func TestFormOpensOnTheFirstField(t *testing.T) {
	tf := newTestForm(t)
	at, isButton := tf.form.Focused()
	if isButton || at != 0 {
		t.Fatalf("focus is on index %d (button %v), want the first field", at, isButton)
	}
	if !tf.form.Fields()[0].Focused() {
		t.Error("the first field does not have the caret")
	}
}

// Typing has to reach the field with the caret, not the one that was
// added first.
func TestFormTypingGoesToTheFocusedField(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form

	for _, r := range "margit" {
		keyTo(t, f, input.Event{Kind: input.Text, Rune: r, NormalText: true})
	}
	keyTo(t, f, press(input.KeyTab, 0))
	for _, r := range "marcus" {
		keyTo(t, f, input.Event{Kind: input.Text, Rune: r, NormalText: true})
	}

	if got := f.Fields()[0].Text(); got != "margit" {
		t.Errorf("first field = %q, want %q", got, "margit")
	}
	if got := f.Fields()[1].Text(); got != "marcus" {
		t.Errorf("second field = %q, want %q", got, "marcus")
	}
}

// Nothing in the toolkit walks a tab order, so the form has to do it.
func TestFormTabMovesThroughFieldsThenButtons(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form

	want := []struct {
		at     int
		button bool
	}{{1, false}, {0, true}, {1, true}, {0, false}}
	for i, w := range want {
		keyTo(t, f, press(input.KeyTab, 0))
		at, isButton := f.Focused()
		if at != w.at || isButton != w.button {
			t.Fatalf("after %d tabs, focus is %d (button %v), want %d (button %v)",
				i+1, at, isButton, w.at, w.button)
		}
	}
}

func TestFormShiftTabGoesBack(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	keyTo(t, f, press(input.KeyTab, input.ModShift))
	at, isButton := f.Focused()
	if !isButton || at != 1 {
		t.Fatalf("Shift+Tab from the first field went to %d (button %v), want the last button",
			at, isButton)
	}
}

// Only the field with the caret may place the cursor, and moving focus
// to a button has to take it away entirely.
func TestFormMovesTheCaretWithTheFocus(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.SetFocus(true)

	keyTo(t, f, press(input.KeyTab, 0))
	if f.Fields()[0].Focused() {
		t.Error("the first field kept the caret after focus moved on")
	}
	if !f.Fields()[1].Focused() {
		t.Error("the second field did not take the caret")
	}

	keyTo(t, f, press(input.KeyTab, 0)) // onto a button
	for i, fld := range f.Fields() {
		if fld.Focused() {
			t.Errorf("field %d still has the caret while a button is focused", i)
		}
	}
	g := drawForm(f, 60, 24)
	if g.CursorClaimed() {
		t.Error("a form focused on a button still claimed the cursor")
	}
}

// Enter from a field means the first button, which is what the form is
// for. Getting there should not need four tabs.
func TestFormEnterFromAFieldRunsTheFirstButton(t *testing.T) {
	tf := newTestForm(t)
	keyTo(t, tf.form, press(input.KeyEnter, 0))
	if len(tf.ran) != 1 || tf.ran[0] != "connect" {
		t.Fatalf("Enter ran %q, want the first button", tf.ran)
	}
	if tf.closed != 1 {
		t.Errorf("the form was closed %d times after its button worked, want 1", tf.closed)
	}
}

func TestFormEnterOnAButtonRunsThatButton(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	keyTo(t, f, press(input.KeyTab, 0))
	keyTo(t, f, press(input.KeyTab, 0))
	keyTo(t, f, press(input.KeyTab, 0)) // the second button
	keyTo(t, f, press(input.KeyEnter, 0))
	if len(tf.ran) != 1 || tf.ran[0] != "cancel" {
		t.Fatalf("Enter ran %q, want the focused button", tf.ran)
	}
}

// Space is a character in a field and a press on a button. Getting that
// backwards makes a password with a space in it impossible to type.
func TestFormSpaceTypesInAFieldAndPressesAButton(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form

	keyTo(t, f, input.Event{Kind: input.Text, Rune: ' ', NormalText: true})
	if got := f.Fields()[0].Text(); got != " " {
		t.Fatalf("a space in a field gave %q, want it typed", got)
	}
	if len(tf.ran) != 0 {
		t.Fatalf("a space in a field ran %q", tf.ran)
	}

	keyTo(t, f, press(input.KeyTab, 0))
	keyTo(t, f, press(input.KeyTab, 0))
	keyTo(t, f, press(input.KeySpace, 0))
	if len(tf.ran) != 1 || tf.ran[0] != "connect" {
		t.Fatalf("Space on a button ran %q, want the button", tf.ran)
	}
}

// A button that failed leaves the form open, with the reason shown and
// what was typed still there to correct.
func TestFormKeepsTheFormOpenWhenAButtonFails(t *testing.T) {
	tf := newTestForm(t)
	tf.fail = errors.New("no route to host")
	f := tf.form
	f.Fields()[0].SetText("margit")

	keyTo(t, f, press(input.KeyEnter, 0))
	if tf.closed != 0 {
		t.Fatalf("the form closed after its button failed")
	}
	if f.Error() == nil || f.Error().Error() != "no route to host" {
		t.Fatalf("error = %v, want the one the button returned", f.Error())
	}
	if got := f.Fields()[0].Text(); got != "margit" {
		t.Errorf("the form lost what was typed: %q", got)
	}
	if !strings.Contains(gridText(drawForm(f, 60, 24)), "no route to host") {
		t.Error("the reason was not drawn")
	}
}

// A button that keeps the form open can say why itself, because the last
// failure is taken off before it runs rather than after.
//
// The go-to dialog reads a directory and hears back later. Clearing after
// the button ran would wipe the reason it had just put there.
func TestFormAKeptButtonCanSayWhyItself(t *testing.T) {
	f := NewForm("Go to", func() {})
	f.Style = formStyled()
	f.AddButton(Button{Title: "Go", Keep: true, Do: func() error {
		f.SetError(errors.New("there is no such directory"))
		return nil
	}})
	f.Layout(Size{Cols: 60, Rows: 24})
	f.SetFocus(true)

	if err := f.press(0); err != nil {
		t.Fatalf("press: %v", err)
	}
	if got := f.ErrorText(); got != "there is no such directory" {
		t.Fatalf("the form says %q, want what the button put there", got)
	}
}

// A button that keeps the form open takes the last failure off it when
// it works.
//
// A form with two buttons that both stay is pressed more than once, and
// an error left over from an earlier press reads as belonging to the one
// that just worked.
func TestFormAKeptButtonThatWorksClearsTheError(t *testing.T) {
	var fail error
	closed := 0
	f := NewForm("An agent may work in this pane", func() { closed++ })
	f.Style = formStyled()
	f.AddButton(Button{Title: "Copy the prompt", Keep: true, Do: func() error { return fail }})
	f.Layout(Size{Cols: 60, Rows: 24})
	f.SetFocus(true)

	fail = errors.New("the clipboard is not available")
	if err := f.press(0); err != nil {
		t.Fatalf("press: %v", err)
	}
	if f.Error() == nil {
		t.Fatal("the form does not say why the press failed")
	}

	fail = nil
	if err := f.press(0); err != nil {
		t.Fatalf("press: %v", err)
	}
	if f.Error() != nil {
		t.Errorf("the form still shows %v, from the press before", f.Error())
	}
	if strings.Contains(gridText(drawForm(f, 60, 24)), "clipboard") {
		t.Error("why the earlier press failed is still drawn")
	}
	if closed != 0 {
		t.Errorf("a button that keeps the form open closed it %d times", closed)
	}
}

func TestFormEscapeCloses(t *testing.T) {
	tf := newTestForm(t)
	keyTo(t, tf.form, press(input.KeyEscape, 0))
	if tf.closed != 1 {
		t.Fatalf("Escape closed the form %d times, want 1", tf.closed)
	}
	if len(tf.ran) != 0 {
		t.Errorf("Escape ran %q, want nothing", tf.ran)
	}
}

func TestFormClickOnAFieldMovesTheFocus(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	drawForm(f, 60, 24)
	box := f.Box()

	// The second row of fields.
	y := box.Y + f.rowsTop() + 1
	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft,
		Col: box.X + f.fieldX(), Row: y,
	})
	at, isButton := f.Focused()
	if isButton || at != 1 {
		t.Fatalf("clicking the second field focused %d (button %v)", at, isButton)
	}
}

// Clicking in the middle of a value puts the caret there, so a long
// hostname can be corrected where the mistake is.
func TestFormClickPutsTheCaretWhereItLanded(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.Fields()[0].SetText("margit.skalarit.net")
	drawForm(f, 60, 24)
	box := f.Box()

	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft,
		Col: box.X + f.fieldX() + 6, Row: box.Y + f.rowsTop(),
	})
	if got := f.Fields()[0].Caret(); got != 6 {
		t.Fatalf("caret = %d, want 6", got)
	}
}

func TestFormClickOnAButtonRunsIt(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	drawForm(f, 60, 24)
	box := f.Box()

	at := f.buttonCols()[1]
	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft,
		Col: box.X + at, Row: box.Y + f.buttonsRow(),
	})
	if len(tf.ran) != 1 || tf.ran[0] != "cancel" {
		t.Fatalf("clicking the second button ran %q", tf.ran)
	}
}

func TestFormClickOutsideCloses(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	drawForm(f, 60, 24)

	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft, Col: 0, Row: 0,
	})
	if tf.closed != 1 {
		t.Fatalf("a click outside closed the form %d times, want 1", tf.closed)
	}
}

// The dialog covers the whole area, so a drag must not reach the pane
// behind it and select text nobody can see.
func TestFormSwallowsDrags(t *testing.T) {
	tf := newTestForm(t)
	took, _ := tf.form.HandleMouse(input.MouseEvent{Kind: input.MouseMove, Col: 0, Row: 0})
	if !took {
		t.Error("a drag travelled through the dialog")
	}
}

func TestFormDrawsItsTitleLabelsAndButtons(t *testing.T) {
	tf := newTestForm(t)
	text := gridText(drawForm(tf.form, 60, 24))
	for _, want := range []string{"Connect to a server", "Host", "User", "Connect", "Cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q was not drawn", want)
		}
	}
}

// A confirm dialog has no fields: the lines are the whole point, and a
// host key fingerprint has to be readable.
func TestConfirmDrawsItsLines(t *testing.T) {
	closed := 0
	lines := []string{"margit.skalarit.net:22", "SHA256:abcdef0123456789"}
	f := NewConfirm("Unknown host key", lines, func() { closed++ })
	f.Style = formStyled()
	f.AddButton(Button{Title: "Connect", Do: func() error { return nil }})
	f.AddButton(Button{Title: "Cancel", Do: func() error { return nil }})

	text := gridText(drawForm(f, 60, 24))
	for _, want := range append(lines, "Unknown host key") {
		if !strings.Contains(text, want) {
			t.Errorf("%q was not drawn", want)
		}
	}
	// With no fields, the first button has the focus and Enter presses it.
	at, isButton := f.Focused()
	if !isButton || at != 0 {
		t.Fatalf("focus is %d (button %v), want the first button", at, isButton)
	}
}

// A form must draw in the room it is given rather than trusting the size
// it was told, or a window shrunk while a dialog is open draws outside it.
func TestFormInATinyAreaDrawsNothing(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.Layout(Size{Cols: 6, Rows: 3})
	if box := f.Box(); !box.Empty() {
		t.Fatalf("box = %+v in a 6x3 area, want nothing", box)
	}
	// Drawing anyway must not panic or write outside the view.
	drawForm(f, 6, 3)
}

func TestFormBoxStaysInsideTheArea(t *testing.T) {
	tf := newTestForm(t)
	for _, size := range []Size{{Cols: 20, Rows: 10}, {Cols: 60, Rows: 24}, {Cols: 200, Rows: 60}} {
		tf.form.Layout(size)
		box := tf.form.Box()
		if box.Empty() {
			continue
		}
		if box.X < 0 || box.Y < 0 || box.X+box.Cols > size.Cols || box.Y+box.Rows > size.Rows {
			t.Errorf("box %+v falls outside a %dx%d area", box, size.Cols, size.Rows)
		}
	}
}

// What is drawn and what a click lands on have to be the same rows.
//
// They used to be worked out twice: the buttons from the height the box
// actually got, everything else from the height it asked for. At 24x9
// that put the buttons on top of the first field, and clicking the
// Connect button you could see focused a field you could not.
func TestFormDrawsAndRoutesTheSameRows(t *testing.T) {
	for _, size := range []Size{
		{Cols: 24, Rows: 9}, {Cols: 16, Rows: 10}, {Cols: 40, Rows: 12},
		{Cols: 60, Rows: 24}, {Cols: 80, Rows: 40},
	} {
		tf := newTestForm(t)
		f := tf.form
		g := drawForm(f, size.Cols, size.Rows)
		box := f.Box()
		if box.Empty() {
			continue
		}
		l := f.layout()

		// Nothing may share the button row.
		if l.buttonRow <= l.fieldsTop+l.fields-1 && l.fields > 0 {
			t.Errorf("%dx%d: fields end at row %d and the buttons are at %d",
				size.Cols, size.Rows, l.fieldsTop+l.fields-1, l.buttonRow)
		}
		// Every field the form will route a click to must be drawn.
		if l.fields != len(f.Fields()) {
			t.Errorf("%dx%d: %d of %d fields fit, so one is reachable but not on screen",
				size.Cols, size.Rows, l.fields, len(f.Fields()))
		}
		// And everything lands inside the box.
		if l.buttonRow >= box.Rows || l.errRow >= box.Rows || l.title >= box.Rows {
			t.Errorf("%dx%d: layout %+v falls outside a box %d rows tall",
				size.Cols, size.Rows, l, box.Rows)
		}
		// The button the user can see is the button they can press.
		for i, at := range f.buttonCols() {
			if at < 0 {
				continue
			}
			got, ok := f.buttonAt(at)
			if !ok || got != i {
				t.Errorf("%dx%d: the column button %d is drawn at routes to %d (%v)",
					size.Cols, size.Rows, i, got, ok)
			}
			if at < formPad || at >= box.Cols {
				t.Errorf("%dx%d: button %d is drawn at column %d, outside the box",
					size.Cols, size.Rows, i, at)
			}
		}
		_ = g
	}
}

// A dialog with no room for its fields does not open at all. Drawing it
// without them leaves the user typing a password into a row that is not
// on screen.
func TestFormWithNoRoomForItsFieldsDoesNotOpen(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	// Two fields need more than eight rows once the title, the error
	// line and the buttons are counted.
	f.Layout(Size{Cols: 40, Rows: 8})
	if box := f.Box(); !box.Empty() {
		t.Fatalf("box = %+v in a 40x8 area, want nothing", box)
	}

	// And it takes nothing but Escape while it cannot be seen.
	for _, r := range "secret" {
		keyTo(t, f, input.Event{Kind: input.Text, Rune: r, NormalText: true})
	}
	if got := f.Fields()[0].Text(); got != "" {
		t.Errorf("an invisible dialog took %q", got)
	}
	keyTo(t, f, press(input.KeyEnter, 0))
	if len(tf.ran) != 0 {
		t.Errorf("an invisible dialog ran %q", tf.ran)
	}
	keyTo(t, f, press(input.KeyEscape, 0))
	if tf.closed != 1 {
		t.Errorf("Escape closed an invisible dialog %d times, want 1", tf.closed)
	}
}

// Space with the caret in a field is a character, not a button press. A
// password with a space in it has to be typeable.
//
// It is still swallowed: the dialog covers what is behind it, and the
// space itself arrives as text, which the field takes.
func TestFormSpaceKeyInAFieldPressesNothing(t *testing.T) {
	tf := newTestForm(t)
	took, _ := tf.form.HandleKey(press(input.KeySpace, 0))
	if len(tf.ran) != 0 {
		t.Fatalf("Space with the caret in a field ran %q", tf.ran)
	}
	if !took {
		t.Error("Space went past the dialog to whatever is behind it")
	}
}

// A chord the form never offered is not the key it is spelled with, and
// it does not reach what is behind the dialog either.
//
// Ctrl+Tab is bound to the next pane, and moving the form's focus on it
// answers a key the user pressed for something else. Handing it on is
// worse: the window's own chords act on a pane the dialog is covering,
// and the paste chord types into a shell nobody can see.
func TestFormTakesNoChordItNeverOffered(t *testing.T) {
	for _, ev := range []input.Event{
		press(input.KeyTab, input.ModCtrl),
		press(input.KeyDown, input.ModAlt),
		press(input.KeyEscape, input.ModCtrl),
		press(input.KeyV, input.ModCtrl|input.ModShift),
		press(input.KeyEnter, input.ModCtrl),
	} {
		tf := newTestForm(t)
		was, _ := tf.form.Focused()
		took, err := tf.form.HandleKey(ev)
		if err != nil {
			t.Fatalf("%v: %v", ev.Key, err)
		}
		if !took {
			t.Errorf("%v went past the dialog to whatever is behind it", ev.Key)
		}
		if len(tf.ran) != 0 {
			t.Errorf("%v pressed %q", ev.Key, tf.ran)
		}
		if tf.closed != 0 {
			t.Errorf("%v closed the dialog", ev.Key)
		}
		if now, _ := tf.form.Focused(); now != was {
			t.Errorf("%v moved the focus from %d to %d", ev.Key, was, now)
		}
	}
}

// A dialog opens from the pump and input is polled in the same frame, so
// the repeats of the key that opened it must not answer it.
func TestFormIgnoresAHeldKeyOnAButton(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.FocusButton(0)

	keyTo(t, f, input.Event{Kind: input.KeyRepeat, Key: input.KeyEnter})
	keyTo(t, f, input.Event{Kind: input.KeyRepeat, Key: input.KeySpace})
	if len(tf.ran) != 0 {
		t.Fatalf("a held key ran %q", tf.ran)
	}
	keyTo(t, f, press(input.KeyEnter, 0))
	if len(tf.ran) != 1 {
		t.Fatalf("a fresh press ran %q, want the button once", tf.ran)
	}
}

// A question whose safe answer is "no" opens on the button that says no.
func TestFormFocusButtonChoosesWhereItOpens(t *testing.T) {
	closed := 0
	f := NewConfirm("Unknown host key", []string{"a fingerprint"}, func() { closed++ })
	f.Style = formStyled()
	var ran []string
	f.AddButton(Button{Title: "Connect", Do: func() error { ran = append(ran, "connect"); return nil }})
	f.AddButton(Button{Title: "Cancel", Do: func() error { ran = append(ran, "cancel"); return nil }})
	f.FocusButton(1)
	f.Layout(Size{Cols: 60, Rows: 24})

	at, isButton := f.Focused()
	if !isButton || at != 1 {
		t.Fatalf("focus is %d (button %v), want the second button", at, isButton)
	}
	keyTo(t, f, press(input.KeyEnter, 0))
	if len(ran) != 1 || ran[0] != "cancel" {
		t.Fatalf("Enter ran %q, want the focused button", ran)
	}
}

// A button with no room is left out rather than drawn over the ones that
// fit. grid.View.Sub shifts a negative origin to zero instead of
// clipping it, so a button laid out past the left edge would print its
// middle at the left edge.
func TestFormDropsAButtonThatDoesNotFit(t *testing.T) {
	closed := 0
	f := NewForm("Narrow", func() { closed++ })
	f.Style = formStyled()
	f.AddButton(Button{Title: "A rather long button"})
	f.AddButton(Button{Title: "Another long one"})
	f.Layout(Size{Cols: 24, Rows: 20})

	box := f.Box()
	if box.Empty() {
		t.Fatal("the form drew no box in 24 columns, so there is no button to check; " +
			"give the form a wider layout or a shorter title")
	}
	for i, at := range f.buttonCols() {
		if at >= 0 && at < formPad {
			t.Errorf("button %d is drawn at column %d, left of the padding", i, at)
		}
	}
}

// Clicking the label you can see focuses the field beside it.
//
// This reads the drawn grid rather than asking the form where it put
// things: the painter and the click router each used to work the rows
// out for themselves, so they could drift apart and every test that
// asked the router would agree with the router.
func TestFormClickLandsOnTheFieldThatWasDrawn(t *testing.T) {
	for _, size := range []Size{{Cols: 24, Rows: 12}, {Cols: 40, Rows: 14}, {Cols: 60, Rows: 24}} {
		tf := newTestForm(t)
		f := tf.form
		g := drawForm(f, size.Cols, size.Rows)
		box := f.Box()
		if box.Empty() {
			continue
		}

		// Find the row the second field's label was actually drawn on.
		want := -1
		_, rows := g.Size()
		for y := range rows {
			if strings.Contains(rowOf(g, y), "User") {
				want = y
				break
			}
		}
		if want < 0 {
			t.Fatalf("%dx%d: the User label was not drawn", size.Cols, size.Rows)
		}

		mouseTo(t, f, input.MouseEvent{
			Kind: input.MousePress, Button: input.MouseLeft,
			Col: box.X + f.fieldX(), Row: want,
		})
		at, isButton := f.Focused()
		if isButton || at != 1 {
			t.Errorf("%dx%d: clicking the row the User label is drawn on focused %d (button %v)",
				size.Cols, size.Rows, at, isButton)
		}
	}
}

// The same from the other side: the button the user can see is the one
// the click runs.
func TestFormClickLandsOnTheButtonThatWasDrawn(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	g := drawForm(f, 40, 16)
	box := f.Box()

	want := -1
	_, rows := g.Size()
	for y := range rows {
		if strings.Contains(rowOf(g, y), "Cancel") {
			want = y
			break
		}
	}
	if want < 0 {
		t.Fatal("the Cancel button was not drawn")
	}

	at := f.buttonCols()[1]
	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft,
		Col: box.X + at, Row: want,
	})
	if len(tf.ran) != 1 || tf.ran[0] != "cancel" {
		t.Fatalf("clicking the row Cancel is drawn on ran %q", tf.ran)
	}
}

// With more hint lines than fit, the fields move up. A click router that
// counted all the lines would then aim below every one of them.
func TestFormClickLandsWhenHintLinesAreElided(t *testing.T) {
	closed := 0
	f := NewForm("Sign in", func() { closed++ })
	f.Style = formStyled()
	f.Lines = []string{"one", "two", "three", "four", "five", "six", "seven"}
	f.AddField("User", nil)
	f.AddField("Password", nil)
	f.AddButton(Button{Title: "Go"})
	f.SetFocus(true)

	g := drawForm(f, 40, 14)
	box := f.Box()
	if box.Empty() {
		t.Fatal("no box")
	}
	if l := f.layout(); len(l.lines) == len(f.Lines) {
		t.Fatalf("all %d hint lines fitted, so nothing was elided; give the form more lines",
			len(f.Lines))
	}

	want := -1
	_, rows := g.Size()
	for y := range rows {
		if strings.Contains(rowOf(g, y), "Password") {
			want = y
			break
		}
	}
	if want < 0 {
		t.Fatal("the Password label was not drawn")
	}
	mouseTo(t, f, input.MouseEvent{
		Kind: input.MousePress, Button: input.MouseLeft,
		Col: box.X + f.fieldX(), Row: want,
	})
	if at, isButton := f.Focused(); isButton || at != 1 {
		t.Fatalf("clicking the Password row focused %d (button %v)", at, isButton)
	}
}

// A row of buttons that does not fit in the usual width makes the dialog
// wider rather than dropping one.
//
// A button that is not drawn cannot be clicked, and the one dropped is
// the first -- which is the one Enter presses from a field. The user
// would be pressing a button that is not on screen.
func TestFormGrowsToFitItsButtons(t *testing.T) {
	f := NewForm("Tunnel over a machine with a long name", nil)
	f.Style = formStyled()
	f.AddField("Listen on", nil)
	f.AddButton(Button{Title: "Listen here and also over there"})
	f.AddButton(Button{Title: "Listen on the other machine"})
	f.AddButton(Button{Title: "Cancel"})
	f.Layout(Size{Cols: 120, Rows: 24})

	for i, at := range f.buttonCols() {
		if at < 0 {
			t.Fatalf("button %d (%q) has nowhere to be drawn in a box %d wide",
				i, f.buttons[i].Title, f.box().Cols)
		}
	}
	// And it is still inside the window.
	if box := f.box(); box.X < 0 || box.X+box.Cols > 120 {
		t.Fatalf("the box is %d wide at column %d, in a window 120 wide", box.Cols, box.X)
	}
}

// A window too narrow for every button leaves some undrawn. One that is
// not drawn is not pressed either, and the focus steps over it: a dialog
// whose focus is on something invisible has nowhere the user can see.
func TestFormWillNotPressAButtonItCannotShow(t *testing.T) {
	f := NewForm("Tunnel", nil)
	f.Style = formStyled()
	f.AddField("Listen on", nil)
	var ran []string
	f.AddButton(Button{Title: "Listen here", Do: func() error {
		ran = append(ran, "here")
		return nil
	}})
	f.AddButton(Button{Title: "Cancel", Do: func() error {
		ran = append(ran, "cancel")
		return nil
	}})
	// Room for the box and one button, not two.
	f.Layout(Size{Cols: 22, Rows: 24})

	cols := f.buttonCols()
	if cols[0] >= 0 {
		t.Fatalf("both buttons fit in a box %d wide, so no button is left undrawn; make the form narrower",
			f.box().Cols)
	}

	// Enter from the field means the first button, which is not there.
	f.SetFocus(true)
	if _, err := f.HandleKey(press(input.KeyEnter, 0)); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	if len(ran) != 0 {
		t.Fatalf("a button nobody can see was pressed: %v", ran)
	}
	if f.Error() == nil {
		t.Fatal("nothing said why Enter did nothing")
	}

	// And Tab steps over it, onto the one that is drawn.
	keyTo(t, f, press(input.KeyTab, 0))
	at, isButton := f.Focused()
	if !isButton {
		t.Fatalf("Tab left the focus on field %d", at)
	}
	if cols[at] < 0 {
		t.Fatalf("Tab landed on button %d, which has nowhere to be drawn", at)
	}
}

// A dialog leaves its fields room to type in.
//
// These fields hold paths and addresses. A field a third the width of
// the box scrolls what was typed out of sight, so the user is correcting
// something they cannot see.
func TestAFormGivesItsFieldsRoomToType(t *testing.T) {
	// Long enough to be worth seeing all of, and no longer than what
	// these dialogs are really asked for.
	const path = "/home/somebody/.ssh/id_ed25519_work"

	f := NewForm("Add a server", nil)
	f.Style = formStyled()
	f.AddField("Name", NewField())
	f.AddField("Key file", NewField())
	f.Layout(Size{Cols: 100, Rows: 30})

	box := f.box()
	if box.Empty() {
		t.Fatal("the dialog has no room at all")
	}
	room := box.Cols - formPad - f.fieldX()
	if want := grid.StringWidth(path); room < want {
		t.Fatalf("a field is %d columns in a %d-column dialog, want at least %d for %q",
			room, box.Cols, want, path)
	}
}

// An error widens the dialog, and the fields are laid out for the box
// they are now in.
//
// A field scrolls to keep the caret in view and can only do that once it
// has been told how much room it has. Waiting for Draw to work the width
// out is what the Layout and Draw split exists to avoid.
func TestAFormThatGrewLaysItsFieldsOutAgain(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	was := f.Fields()[0].cols

	f.SetError(errors.New(strings.Repeat("that did not work, ", 4)))

	now := f.Fields()[0].cols
	if now <= was {
		t.Fatalf("the field is %d columns wide in a box the error widened, was %d", now, was)
	}
	if want := f.box().Cols - formPad - f.fieldX(); now != want {
		t.Errorf("the field is %d columns wide, want %d for the box it is in", now, want)
	}
}

// A long error is wrapped over the lines the dialog can spare rather
// than cut off at the first one.
//
// The reason something failed is what the line is for, and half a
// sentence says nothing useful. The buttons stay where they were: the
// box grows instead of the error walking over a field.
func TestAFormWrapsALongError(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	was := f.layout().buttonRow

	long := "could not reach margit.skalarit.net on port 22: the machine " +
		"answered and then said nothing, so the connection was given up on"
	f.SetError(errors.New(long))

	l := f.layout()
	if len(l.errLines) < 2 {
		t.Fatalf("the error is on %d lines: %q", len(l.errLines), l.errLines)
	}
	if l.errRow+len(l.errLines) != l.buttonRow {
		t.Errorf("the error ends at row %d and the buttons are at %d",
			l.errRow+len(l.errLines), l.buttonRow)
	}
	if l.buttonRow <= was {
		t.Errorf("the buttons are at row %d, want the box to have grown from %d", l.buttonRow, was)
	}
	// Nothing of it is lost between the lines.
	if joined := strings.Join(l.errLines, " "); !strings.Contains(joined, "said nothing") {
		t.Errorf("the error reads %q", joined)
	}
}

// A long error is shown whole: it takes as many rows as the window can
// give it, and nothing of it is cut away.
//
// The reason something failed is what the line is for. A dialog that
// shows half of it and marks the rest with an ellipsis shows the half
// that is usually the least use -- and the whole of it is what the user
// wants to paste into a message to somebody.
func TestAFormShowsALongErrorWhole(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.Layout(Size{Cols: 60, Rows: 40})

	long := strings.Repeat("this went wrong and then so did that, ", 6)
	f.SetError(errors.New(long))

	l := f.layout()
	joined := strings.Join(l.errLines, " ")
	for word := range strings.FieldsSeq(long) {
		if !strings.Contains(joined, word) {
			t.Fatalf("the error is missing %q:\n%s", word, joined)
		}
	}
	if strings.Contains(joined, "…") {
		t.Errorf("the error was cut: %q", joined)
	}
}

// A window too short for the whole error still shows the dialog, with as
// much of the error as there is room for.
func TestAFormInAShortWindowShowsWhatFits(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.Layout(Size{Cols: 60, Rows: 14})

	f.SetError(errors.New(strings.Repeat("this went wrong and then so did that, ", 20)))

	l := f.layout()
	if f.box().Empty() {
		t.Fatal("the dialog closed rather than showing what fits")
	}
	if len(l.errLines) == 0 {
		t.Fatal("the dialog shows no part of the error")
	}
	if l.errRow+len(l.errLines) != l.buttonRow {
		t.Errorf("the error ends at row %d and the buttons are at %d",
			l.errRow+len(l.errLines), l.buttonRow)
	}
	if l.errRow < l.fieldsTop+l.fields {
		t.Errorf("the error starts at row %d, over the fields that end at %d",
			l.errRow, l.fieldsTop+l.fields)
	}
}

// The error can be copied with the window's own copy chord, because a
// reason worth reading is a reason worth pasting somewhere.
func TestTheCopyChordCopiesAFormError(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	var copied string
	f.Copy = func(s string) { copied = s }
	f.CopyChord = func(ev input.Event) bool {
		return ev.Key == input.KeyC && ev.Mods == input.ModCtrl|input.ModShift
	}
	f.SetError(errors.New("could not reach margit.skalarit.net"))

	took, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift))
	if err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	if !took {
		t.Error("the copy chord went past the dialog")
	}
	if copied != "could not reach margit.skalarit.net" {
		t.Errorf("it copied %q", copied)
	}
}

// A dialog whose point is a line to run somewhere else copies that line,
// so the copy chord is worth pressing on a form that is showing no
// error.
func TestTheCopyChordCopiesWhatAFormSaysIsCopyable(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	var copied string
	f.Copy = func(s string) { copied = s }
	f.CopyChord = func(ev input.Event) bool {
		return ev.Key == input.KeyC && ev.Mods == input.ModCtrl|input.ModShift
	}
	f.Copyable = `claude mcp add kakel -- "kakel.exe" -mcp`

	if _, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift)); err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	if copied != f.Copyable {
		t.Errorf("it copied %q, want %q", copied, f.Copyable)
	}

	// An error is what the user reached for the chord about, so it wins
	// while it is on screen.
	f.SetError(errors.New("could not write the config"))
	if _, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift)); err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	if copied != "could not write the config" {
		t.Errorf("with an error showing it copied %q", copied)
	}

	// And the line comes back once the error has gone.
	f.SetError(nil)
	took, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift))
	if err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	// Taken here, so the chord does not go on to whatever is behind the
	// dialog and copy something else as well.
	if !took {
		t.Error("the copy chord went past the dialog")
	}
	if copied != f.Copyable {
		t.Errorf("after the error cleared it copied %q", copied)
	}

	// A form with nothing to copy copies nothing, rather than handing
	// the clipboard an empty string.
	copied = "not touched"
	f.Copyable = ""
	if _, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift)); err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	if copied != "not touched" {
		t.Errorf("a form with nothing to copy copied %q", copied)
	}
}

// A dialog that was never given a clipboard takes the chord and does
// nothing, rather than taking the window down with it.
func TestTheCopyChordOnAFormWithNoClipboardDoesNothing(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.Copy = nil
	f.CopyChord = func(ev input.Event) bool {
		return ev.Key == input.KeyC && ev.Mods == input.ModCtrl|input.ModShift
	}
	f.Copyable = "something worth copying"
	f.SetError(errors.New("and an error too"))

	took, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift))
	if err != nil {
		t.Fatalf("the copy chord: %v", err)
	}
	if !took {
		t.Error("the copy chord went past the dialog")
	}
}

// A far end can put anything in an error, and it is drawn into a grid.
func TestAFormErrorIsCleanedBeforeItIsDrawn(t *testing.T) {
	tf := newTestForm(t)
	tf.form.SetError(errors.New("refused: \x1b[2Jtry\r\nsomewhere else"))

	got := tf.form.ErrorText()
	if strings.ContainsAny(got, "\x1b\r") {
		t.Fatalf("the error reads %q, want nothing a grid cannot draw", got)
	}
	if !strings.Contains(got, "try\nsomewhere else") {
		t.Errorf("the error reads %q, want the line break kept", got)
	}
}

// Shift+Insert pastes into a field, because that is what X11 and a great
// many terminals use and it is in plenty of fingers.
//
// It has to be the field that takes it. A form swallows what it does not
// use, so a paste chord the field declined would land nowhere at all.
func TestShiftInsertPastesIntoAFormField(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	fld := f.Fields()[0]
	fld.Paste = func(got func(string)) { got("margit") }

	took, err := f.HandleKey(press(input.KeyInsert, input.ModShift))
	if err != nil {
		t.Fatalf("shift+insert: %v", err)
	}
	if !took {
		t.Error("shift+insert went past the dialog")
	}
	if fld.Text() != "margit" {
		t.Errorf("the field holds %q", fld.Text())
	}
}

// A dialog told the same lines again writes the same cells, so a dialog
// refreshed on every frame leaves the layer alone.
func TestAFormGivenTheSameLinesAgainDirtiesNothing(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.SetLines([]string{"12 of 40 files", "3.2 MB of 9.0 MB"})

	g := grid.New(60, 24, color.RGBA{}, color.RGBA{})
	f.Layout(Size{Cols: 60, Rows: 24})
	f.Draw(g.View())
	g.ClearDirty()

	f.SetLines([]string{"12 of 40 files", "3.2 MB of 9.0 MB"})
	f.Draw(g.View())
	if g.AnyDirty() {
		t.Fatal("a dialog told the same lines again dirtied the layer")
	}
	// The second draw wrote the same cells, not no cells.
	if !strings.Contains(gridText(g), "12 of 40 files") {
		t.Fatalf("the lines are not on screen:\n%s", gridText(g))
	}
}

// New lines change the shape of the box, so the fields are laid out
// again: one that kept its old width would scroll its text to a caret
// that is somewhere else now.
func TestAFormGivenNewLinesLaysItsFieldsOutAgain(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	was := f.Fields()[0].cols

	f.SetLines([]string{strings.Repeat("a long line of it, ", 4)})

	now := f.Fields()[0].cols
	if now <= was {
		t.Fatalf("the field is %d columns wide in a box the lines widened, was %d", now, was)
	}
	if want := f.box().Cols - formPad - f.fieldX(); now != want {
		t.Errorf("the field is %d columns wide, want %d for the box it is in", now, want)
	}
	if !strings.Contains(gridText(drawForm(f, 60, 24)), "a long line of it") {
		t.Error("the new lines were not drawn")
	}
}

// A dialog whose choices change swaps its buttons, and the focus stays
// where the user left it.
func TestAFormSwapsItsButtons(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.FocusButton(1)

	var ran string
	f.SetButtons([]Button{
		{Title: "Repeat", Do: func() error { ran = "repeat"; return nil }},
		{Title: "Close"},
	})

	if titles := f.buttonTitles(); len(titles) != 2 || titles[0] != "Repeat" || titles[1] != "Close" {
		t.Fatalf("the dialog offers %v", titles)
	}
	if at, isButton := f.Focused(); !isButton || at != 1 {
		t.Fatalf("the focus is on %d (button %v), want the second button still", at, isButton)
	}
	if got := gridText(drawForm(f, 60, 24)); !strings.Contains(got, "Repeat") ||
		strings.Contains(got, "Cancel") {
		t.Fatalf("the dialog draws\n%s\nwant the buttons it was given", got)
	}
	// And the new buttons are what a press runs.
	keyTo(t, f, press(input.KeyTab, 0))
	keyTo(t, f, press(input.KeyEnter, 0))
	if ran != "repeat" {
		t.Fatalf("pressing the first button ran %q", ran)
	}
}

// A dialog left with fewer buttons than the focus was on moves the focus
// to one that is there, rather than leaving it on a button nobody can
// see.
func TestAFormWithFewerButtonsMovesTheFocus(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	f.FocusButton(1)

	f.SetButtons([]Button{{Title: "Close"}})

	at, isButton := f.Focused()
	if !isButton || at != 0 {
		t.Fatalf("the focus is on %d (button %v), want the only button left", at, isButton)
	}
}

// Buttons are part of what the box is wide enough for, so swapping them
// lays the fields out again: one that kept its old width would scroll
// its text to a caret that is somewhere else now.
func TestAFormThatSwappedItsButtonsLaysItsFieldsOutAgain(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	was := f.Fields()[0].cols

	f.SetButtons([]Button{{Title: strings.Repeat("a wide button ", 4)}})

	now := f.Fields()[0].cols
	if now <= was {
		t.Fatalf("the field is %d columns wide in a box the buttons widened, was %d", now, was)
	}
	if want := f.box().Cols - formPad - f.fieldX(); now != want {
		t.Errorf("the field is %d columns wide, want %d for the box it is in", now, want)
	}
}

// A dialog told the least room it may have keeps its box as the text in
// it changes, so a line of numbers does not shuffle the box sideways
// every time one of them grows a digit.
func TestAFormWithMinColsKeepsItsBox(t *testing.T) {
	f := NewConfirm("Copy one.txt", []string{"0 B of 9.0 MB"}, nil)
	f.Style = formStyled()
	f.MinCols = 46
	f.Layout(Size{Cols: 80, Rows: 24})
	was := f.Box()

	f.SetLines([]string{"3.2 MB of 9.0 MB, 12 of 40 files"})
	if now := f.Box(); now != was {
		t.Fatalf("the box moved from %+v to %+v as the numbers grew", was, now)
	}
	// It is the floor, not the width: a line wider than it still fits.
	f.SetLines([]string{strings.Repeat("a much longer line ", 3)})
	if now := f.Box(); now.Cols <= was.Cols {
		t.Fatalf("the box is %d columns for a line too wide for %d", now.Cols, was.Cols)
	}
}

// A click on a tick box turns it over, because a box drawn on screen
// looks like something to click.
func TestClickingATickBoxTurnsItOver(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	box := f.AddTick("Read only", false)
	f.Layout(Size{Cols: 80, Rows: 24})

	at := f.Box()
	row := at.Y + f.rowsTop() + len(f.Fields()) - 1
	col := at.X + f.fieldX()
	if took, err := f.HandleMouse(input.MouseEvent{
		Kind: input.MousePress, Col: col, Row: row,
	}); err != nil || !took {
		t.Fatalf("the click was not taken: %v, %v", took, err)
	}
	if !box.On() {
		t.Error("the click did not tick the box")
	}
	if took, _ := f.HandleMouse(input.MouseEvent{
		Kind: input.MousePress, Col: col, Row: row,
	}); !took || box.On() {
		t.Error("a second click did not untick it")
	}
}

// A shadow under a button is drawn to the right of it and along the row
// under it, a column further right, which is how a DOS program cast one.
func TestAButtonCastsABoxyShadow(t *testing.T) {
	shadowBG := color.RGBA{R: 1, G: 2, B: 3, A: 0xff}
	tf := newTestForm(t)
	tf.form.Style.ButtonShadowBG = shadowBG

	g := drawForm(tf.form, 60, 24)

	row := tf.form.buttonsRow()
	box := tf.form.box()
	at := ButtonColsIn(tf.form.buttonTitles(), box.Cols, formPad)
	if len(at) == 0 || at[0] < 0 {
		t.Fatal("no button fitted")
	}
	width := ButtonWidth(tf.form.buttonTitles()[0])
	// One cell to the right of the button, on its own row, as the bottom
	// half of the cell only: a whole cell stands half a cell taller than
	// the shadow under the button and does not meet it at the corner.
	beside := g.At(box.X+at[0]+width, box.Y+row)
	if beside.Rune != shadowBeside {
		t.Errorf("beside the button is %q, want the bottom half of the cell", beside.Rune)
	}
	if beside.FG != shadowBG {
		t.Errorf("beside the button is drawn in %v, want the shadow %v", beside.FG, shadowBG)
	}
	if beside.BG != tf.form.Style.BG {
		t.Errorf("beside the button sits on %v, want the dialog's own %v",
			beside.BG, tf.form.Style.BG)
	}
	// And the row under it, a column further right, as the top half of
	// the cell only, so the two are one thickness all round the corner.
	for i := 1; i <= width; i++ {
		cell := g.At(box.X+at[0]+i, box.Y+row+1)
		if cell.Rune != shadowUnder {
			t.Errorf("under the button at %d is %q, want the top half of the cell", i, cell.Rune)
		}
		if cell.FG != shadowBG {
			t.Errorf("under the button at %d is drawn in %v, want the shadow %v", i, cell.FG, shadowBG)
		}
		if cell.BG != tf.form.Style.BG {
			t.Errorf("under the button at %d sits on %v, want the dialog's %v",
				i, cell.BG, tf.form.Style.BG)
		}
	}
	// The cell straight under the button's first column is not in the
	// shadow: it is offset, not a box drawn round the button.
	if got := g.At(box.X+at[0], box.Y+row+1).BG; got == shadowBG {
		t.Error("the shadow reaches under the button's own left edge, so it is not offset")
	}
}

// A dialog that casts button shadows keeps a row for them, so the shadow
// does not land on the rule along the bottom.
func TestAButtonShadowGetsARowOfItsOwn(t *testing.T) {
	plain := newTestForm(t)
	plain.form.Layout(Size{Cols: 60, Rows: 24})
	wasRow, wasRows := plain.form.buttonsRow(), plain.form.box().Rows

	shadowed := newTestForm(t)
	shadowed.form.Style.ButtonShadowBG = color.RGBA{A: 0xff}
	shadowed.form.Layout(Size{Cols: 60, Rows: 24})

	if got := shadowed.form.box().Rows; got != wasRows+1 {
		t.Errorf("a dialog casting shadows is %d rows, want one more than the %d without", got, wasRows)
	}
	if got := shadowed.form.buttonsRow(); got != wasRow {
		t.Errorf("the buttons moved to row %d, want the %d they were on", got, wasRow)
	}
	// The row under the buttons is inside the box, not the rule.
	if got, rows := shadowed.form.buttonsRow()+1, shadowed.form.box().Rows; got >= rows-1 {
		t.Errorf("the shadow lands on row %d of %d, which is the rule along the bottom", got, rows)
	}
}

// A dialog that casts no shadow is the size it always was.
func TestNoButtonShadowCostsNoRow(t *testing.T) {
	tf := newTestForm(t)
	tf.form.Layout(Size{Cols: 60, Rows: 24})

	g := drawForm(tf.form, 60, 24)

	box := tf.form.box()
	if got := tf.form.buttonsRow(); got != box.Rows-2 {
		t.Errorf("the buttons are on row %d of %d, want the row above the rule", got, box.Rows)
	}
	// The cell beside a button is the dialog's own ground, not a shadow
	// and not a hole punched through it.
	at := ButtonColsIn(tf.form.buttonTitles(), box.Cols, formPad)
	width := ButtonWidth(tf.form.buttonTitles()[0])
	if got, want := g.At(box.X+at[0]+width, box.Y+tf.form.buttonsRow()).BG, tf.form.Style.BG; got != want {
		t.Errorf("beside the button is %v, want the dialog's own %v", got, want)
	}
	if got, want := g.At(box.X+at[0]+1, box.Y+tf.form.buttonsRow()+1).BG, tf.form.Style.BG; got != want {
		t.Errorf("under the button is %v, want the dialog's own %v", got, want)
	}
}

// The copy chord copies what the focused field has picked out, and the
// dialog's own text only when the field has picked out nothing.
func TestTheCopyChordCopiesAFieldSelectionFirst(t *testing.T) {
	tf := newTestForm(t)
	f := tf.form
	var copied string
	f.Copy = func(s string) { copied = s }
	f.CopyChord = func(ev input.Event) bool {
		return ev.Key == input.KeyC && ev.Mods == input.ModCtrl|input.ModShift
	}
	f.Copyable = "the dialog's own line"
	fld := f.focusedField()
	if fld == nil {
		t.Fatal("the form has no focused field")
	}
	fld.WriteClipboard = func(s string) { copied = s }
	fld.SetText("margit.skalarit.net")
	fld.SelectAll()

	if _, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift)); err != nil {
		t.Fatalf("the copy chord: %v", err)
	}

	if got, want := copied, "margit.skalarit.net"; got != want {
		t.Errorf("it copied %q, want the field's selection %q", got, want)
	}

	// And with nothing picked out, the dialog's own line again.
	copied = ""
	fld.SetCaret(0)
	if _, err := f.HandleKey(press(input.KeyC, input.ModCtrl|input.ModShift)); err != nil {
		t.Fatalf("the copy chord again: %v", err)
	}
	if got, want := copied, "the dialog's own line"; got != want {
		t.Errorf("it copied %q, want %q", got, want)
	}
}

// A form with no buttons keeps the room its list of columns grew into,
// so the first frame after a button comes back does not ask for it
// again.
func TestButtonColsKeepsItsRoomWithNoButtons(t *testing.T) {
	kept := ButtonColsInto(nil, []string{"Connect", "Cancel"}, 40, 2)
	if cap(kept) == 0 {
		t.Fatal("two buttons needed no room, so there is nothing to keep")
	}

	got := ButtonColsInto(kept[:0], nil, 40, 2)

	if cap(got) != cap(kept) {
		t.Errorf("it came back with room for %d, want the %d it had", cap(got), cap(kept))
	}
}

// Left and right walk along the button row, the way they do on a notice
// and on a chooser's buttons.
func TestFormArrowsWalkTheButtonRow(t *testing.T) {
	tf := newTestForm(t)
	n := len(tf.form.Buttons())
	if n < 2 {
		t.Fatalf("the test form has %d buttons, want at least two", n)
	}
	// Onto the first button.
	for range len(tf.form.Fields()) {
		if _, err := tf.form.HandleKey(press(input.KeyTab, 0)); err != nil {
			t.Fatalf("Tab: %v", err)
		}
	}
	if at, isButton := tf.form.Focused(); !isButton || at != 0 {
		t.Fatalf("the focus is at %d (button %v), want the first button", at, isButton)
	}

	if _, err := tf.form.HandleKey(press(input.KeyRight, 0)); err != nil {
		t.Fatalf("Right: %v", err)
	}
	if at, isButton := tf.form.Focused(); !isButton || at != 1 {
		t.Errorf("Right went to %d (button %v), want the second button", at, isButton)
	}
	if _, err := tf.form.HandleKey(press(input.KeyLeft, 0)); err != nil {
		t.Fatalf("Left: %v", err)
	}
	if at, isButton := tf.form.Focused(); !isButton || at != 0 {
		t.Errorf("Left went to %d (button %v), want the first button", at, isButton)
	}
}

// They wrap round the row rather than walking back into the fields: a
// left arrow that put the caret in a field would be typing somewhere
// the user did not ask for.
func TestFormArrowsStayOnTheButtonRow(t *testing.T) {
	tf := newTestForm(t)
	n := len(tf.form.Buttons())
	for range len(tf.form.Fields()) {
		if _, err := tf.form.HandleKey(press(input.KeyTab, 0)); err != nil {
			t.Fatalf("Tab: %v", err)
		}
	}

	if _, err := tf.form.HandleKey(press(input.KeyLeft, 0)); err != nil {
		t.Fatalf("Left: %v", err)
	}
	if at, isButton := tf.form.Focused(); !isButton || at != n-1 {
		t.Errorf("Left off the first button went to %d (button %v), want the last one",
			at, isButton)
	}
	if _, err := tf.form.HandleKey(press(input.KeyRight, 0)); err != nil {
		t.Fatalf("Right: %v", err)
	}
	if at, isButton := tf.form.Focused(); !isButton || at != 0 {
		t.Errorf("Right off the last button went to %d (button %v), want the first one",
			at, isButton)
	}
}

// In a field the arrows are the caret's, so the focus does not move.
func TestFormArrowsInAFieldMoveTheCaret(t *testing.T) {
	tf := newTestForm(t)
	if len(tf.form.Fields()) == 0 {
		t.Skip("the test form has no fields")
	}
	fld := tf.form.Fields()[0]
	fld.SetText("hello")
	if _, err := tf.form.HandleKey(press(input.KeyLeft, 0)); err != nil {
		t.Fatalf("Left: %v", err)
	}
	if _, isButton := tf.form.Focused(); isButton {
		t.Fatal("Left in a field moved the focus to a button")
	}
	if got := fld.Caret(); got != len("hell") {
		t.Errorf("the caret is at %d, want one cluster back from the end", got)
	}
}
