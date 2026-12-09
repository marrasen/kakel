package view

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/app"

	"github.com/marrasen/kakel/internal/sessiontest"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/text"
	"github.com/marrasen/kakel/fonts"
	"github.com/marrasen/kakel/vt"
)

func TestANewWindowOpensOnATerminalOf80By30(t *testing.T) {
	testhome.New(t)
	opts, err := app.ParseOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	win, sh, publish := windowStageOf(t, opts.WindowSize())
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set("p1", screen.Open(sessiontest.New(), vt.DefaultPalette(), quiet))
	t.Cleanup(func() { _ = sh.Get("p1").T.Close() })
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "Terminal 1"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1", FontSize: defaultSize}
	for range 10 {
		publish(st)
	}
	if cols, rows := win.terms["p1"].Cells().Fit(); cols != 80 || rows != 30 {
		t.Fatalf("the window opens on a terminal of %d by %d", cols, rows)
	}
}

func TestTheWindowDrawsInTheFontAndZoomsWithCtrlAndTheWheel(t *testing.T) {
	win, sh, publish := windowStage(t)
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set("p1", screen.Open(sessiontest.New(), vt.DefaultPalette(), quiet))
	t.Cleanup(func() { _ = sh.Get("p1").T.Close() })
	face, err := text.Parse(fonts.DOS)
	if err != nil {
		t.Fatal(err)
	}
	font := app.Font{Name: dosFamily, Faces: [4]*text.Face{face}}
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "Terminal 1"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1", Fonts: []string{defaultFamily, goMonoFamily, dosFamily}, Font: font, FontSize: defaultSize}
	publish(st)
	if win.terms["p1"].Cells().Faces != font.Faces {
		t.Fatal("the terminal is not drawn in the font picked")
	}
	for len(lastWindow.Client().Intents()) > 0 {
		<-lastWindow.Client().Intents()
	}
	box, _ := lastUI.Bounds(win.terms["p1"])
	lastWindow.Input(gi.Scroll{Pos: box.Center(), Delta: geom.Pt(0, zoomNotch), Mods: gi.ModControl})
	lastWindow.Frame(time.Second / 60)
	if in := nextIntent(t); in != (app.FontSize{Step: 1}) {
		t.Fatalf("Ctrl and a notch of the wheel sent %#v", in)
	}
	for id, family := range map[string]string{"font.use.bundled": goMonoFamily, "font.use.default": defaultFamily} {
		if !win.run(id, lastUI) {
			t.Fatalf("%s was not taken", id)
		}
		if in := nextIntent(t); in != (app.PickFont{Name: family}) {
			t.Fatalf("%s sent %#v", id, in)
		}
	}
}

// The terminals take the faces of the font in use, even where its name
// stays the same: the default's name is empty, as is a window's before
// it hears of any font.
func TestTheTerminalsTakeTheFacesOfTheFontInUse(t *testing.T) {
	win, sh, publish := windowStage(t)
	quiet := screen.Hooks{Output: func() {}, Title: func(string) {}, Exit: func() {}, Clipboard: func(string) {}}
	sh.Set("p1", screen.Open(sessiontest.New(), vt.DefaultPalette(), quiet))
	t.Cleanup(func() { _ = sh.Get("p1").T.Close() })
	st := app.State{Panes: []app.Pane{{ID: "p1", Title: "Terminal 1"}}, Layout: boxLayout(&app.Box{Pane: "p1"}), Focus: "p1",
		Fonts: []string{defaultFamily, goMonoFamily, dosFamily}, FontSize: defaultSize}
	publish(st)
	var dejaVu, goMono [4]*text.Face
	for i := range 4 {
		dejaVu[i], goMono[i] = text.DejaVuMono(i&1 != 0, i&2 != 0), text.GoMono(i&1 != 0, i&2 != 0)
	}
	for _, font := range []app.Font{{Faces: dejaVu}, {Name: goMonoFamily, Faces: goMono}, {Faces: dejaVu}} {
		st.Font = font
		publish(st)
		if got := win.terms["p1"].Cells().Faces; got != font.Faces {
			t.Fatalf("in %q, the terminal draws in %v, want %v", font.Name, got, font.Faces)
		}
	}
}

// What the program publishes, as a window first hears it: the default
// font size, and the faces compiled in, in the order offered.
const (
	defaultSize   float32 = 15
	defaultFamily         = "DejaVu Sans Mono (bundled)"
	goMonoFamily          = "Go Mono (bundled)"
	dosFamily             = "PxPlus IBM VGA8"
)
