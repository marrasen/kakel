package app

import (
	"os"
	"testing"

	"github.com/marrasen/kakel/look"

	"github.com/marrasen/kakel/screen"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/text"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
)

func fontApp(t *testing.T) *app {
	t.Helper()
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	set, err := settings.Load(testhome.Dir(t) + "/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	a.themes = look.Load()
	return a
}

func TestTheFontMenuPicksAFace(t *testing.T) {
	a := fontApp(t)
	a.handle(PickFont{Name: dosFamily})
	if f := a.st.Font; f.Name != dosFamily || f.Faces[0] == nil {
		t.Fatalf("picked the DOS face, the font is %q with %v", f.Name, f.Faces)
	}
	a.handle(PickFont{Name: goMonoFamily})
	if f := a.st.Font; f.Name != goMonoFamily || f.Faces != styles(text.GoMono) {
		t.Fatalf("picked Go Mono, the font is %q with %v", f.Name, f.Faces)
	}
	a.handle(PickFont{Name: defaultFamily})
	if f := a.st.Font; f.Name != "" || f.Faces != styles(text.DejaVuMono) {
		t.Fatalf("picked DejaVu Sans Mono, the font is %q with %v", f.Name, f.Faces)
	}
	a.handle(PickFont{Name: "No Such Mono"})
	if len(a.st.Notices) != 1 {
		t.Fatalf("picked a face that is not here, the notices are %+v", a.st.Notices)
	}
}

// A theme leaves the face alone: the one picked stays through every
// theme, previews included.
func TestThemesLeaveTheFontAlone(t *testing.T) {
	a := fontApp(t)
	a.handle(PickFont{Name: dosFamily})
	for _, th := range a.themes {
		a.handle(PreviewTheme{Name: th.Name})
		a.handle(PickTheme{Name: th.Name})
		if a.st.Font.Name != dosFamily {
			t.Fatalf("the theme %s moved the face to %q", th.Name, a.st.Font.Name)
		}
	}
	a.handle(PickTheme{Name: "No Such Theme"})
	if got, _ := a.settings.Theme(); got == "No Such Theme" {
		t.Fatal("a theme not in the list was kept")
	}
}

// The face picked from the Font menu is kept, and the next start draws
// in it: a compiled-in face at once, one on disk once the fonts are
// found, and one no longer here is let go.
func TestTheFontPickedIsKept(t *testing.T) {
	a := fontApp(t)
	a.handle(PickFont{Name: dosFamily})
	if got, ok := a.settings.FontFamily(); !ok || got != dosFamily {
		t.Fatalf("kept %q, %v", got, ok)
	}
	next := fontApp(t)
	next.keptFont, _ = a.settings.FontFamily()
	next.useKeptFont(false)
	if next.st.Font.Name != dosFamily || next.keptFont != "" {
		t.Fatalf("the next start is in %q, still to take %q", next.st.Font.Name, next.keptFont)
	}
	gone := fontApp(t)
	gone.keptFont = "No Such Mono"
	gone.useKeptFont(false)
	if gone.keptFont == "" {
		t.Fatal("a face on disk was given up on before the fonts were found")
	}
	gone.useKeptFont(true)
	if gone.st.Font.Name != "" || gone.keptFont != "" || len(gone.st.Notices) != 0 {
		t.Fatalf("a face no longer here left the font %q, %q to take, notices %+v", gone.st.Font.Name, gone.keptFont, gone.st.Notices)
	}
}

// A kakel starts in DejaVu Sans Mono, its four styles set rather than
// left to gunim, and a setting kept empty, as a kakel that drew in Go
// Mono by default kept it, starts there too.
func TestAKakelStartsInDejaVuSansMono(t *testing.T) {
	for _, kept := range []string{"", "dejavu sans mono (bundled)"} {
		a := fontApp(t)
		a.keptFont = kept
		a.useKeptFont(false)
		if f := a.st.Font; f.Name != "" || f.Faces != styles(text.DejaVuMono) {
			t.Fatalf("kept %q, the font is %q with %v", kept, f.Name, f.Faces)
		}
	}
}

// Go Mono stays on the Font menu: picked, it is kept under its own
// name, and the next start draws in Go Mono itself, not in DejaVu Sans
// Mono, which gunim draws a grid in when it is given no faces.
func TestGoMonoIsKeptAndDrawsInGoMono(t *testing.T) {
	a := fontApp(t)
	a.handle(PickFont{Name: goMonoFamily})
	if got, ok := a.settings.FontFamily(); !ok || got != "Go Mono (bundled)" {
		t.Fatalf("kept %q, %v", got, ok)
	}
	next := fontApp(t)
	next.keptFont, _ = a.settings.FontFamily()
	next.useKeptFont(false)
	f := next.st.Font
	if f.Name != goMonoFamily {
		t.Fatalf("the next start is in %q", f.Name)
	}
	for i, face := range f.Faces {
		bold, italic := i&1 != 0, i&2 != 0
		if face == nil || face != text.GoMono(bold, italic) {
			t.Fatalf("style %d is %v, not Go Mono's", i, face)
		}
	}
	// The faces draw as Go Mono does: its M is as wide as Go Mono's,
	// and not as DejaVu Sans Mono's.
	_, drawn, _ := f.Faces[0].Glyph('M', 300)
	_, goMono, _ := text.GoMono(false, false).Glyph('M', 300)
	_, dejaVu, _ := text.DejaVuSansMono().Glyph('M', 300)
	if drawn != goMono || drawn == dejaVu {
		t.Fatalf("the M is %v wide, Go Mono's is %v and DejaVu Sans Mono's %v", drawn, goMono, dejaVu)
	}
}

// A new window has room for its terminal in the font it opens in: the
// default, or the one kept, measured in that font.
func TestTheFirstWindowFitsTheFontKept(t *testing.T) {
	testhome.New(t)
	dejaVu := firstSize(defaultFontSize, styles(text.DejaVuMono))
	if got := (Options{}).WindowSize(); got != dejaVu {
		t.Fatalf("with no font kept, the window is %v, want %v", got, dejaVu)
	}
	if got := firstSize(defaultFontSize, [4]*text.Face{}); got != dejaVu {
		t.Fatalf("with no faces, the window is %v, want DejaVu Sans Mono's %v", got, dejaVu)
	}
	path, err := settings.Path()
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutFontFamily(dosFamily); err != nil {
		t.Fatal(err)
	}
	dos, err := compiledFaces(dosFamily)
	if err != nil {
		t.Fatal(err)
	}
	want := firstSize(defaultFontSize, dos)
	if got := (Options{}).WindowSize(); got != want || got == dejaVu {
		t.Fatalf("with the DOS face kept, the window is %v, want %v (DejaVu Sans Mono's is %v)", got, want, dejaVu)
	}
}

func TestTheFontSizeIsKept(t *testing.T) {
	a := fontApp(t)
	a.handle(FontSize{Step: 2})
	if size, ok := a.settings.FontSize(); !ok || float32(size) != defaultFontSize+2 {
		t.Fatalf("kept %v, %v", size, ok)
	}
}

func TestAThemesFileThatCannotBeReadIsSaid(t *testing.T) {
	testhome.New(t)
	dir, err := settings.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(themes.Path(dir), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := look.LoadSaying()
	if err == nil {
		t.Fatal("a broken themes file said nothing")
	}
	if len(all) != len(themes.Built()) {
		t.Fatalf("with the file broken, %d themes are left, want the %d built in", len(all), len(themes.Built()))
	}
}

// The Font menu lists the faces compiled in first, DejaVu Sans Mono, Go
// Mono and then the DOS face, at the size a new window opens with; the
// window ticks them by that order.
func TestTheFontsStartWithTheFacesCompiledIn(t *testing.T) {
	a := fontApp(t)
	if len(a.st.Fonts) < 3 || a.st.Fonts[0] != "DejaVu Sans Mono (bundled)" || a.st.Fonts[1] != "Go Mono (bundled)" ||
		a.st.Fonts[2] != "PxPlus IBM VGA8" || a.st.FontSize != 15 {
		t.Fatalf("the fonts are %q at %v", a.st.Fonts, a.st.FontSize)
	}
}

// A shortcut kept for "font.use.bundled" still picks Go Mono, as in
// gridterm, and the default has a command of its own.
func TestTheFacesCompiledInHaveCommandsOfTheirOwn(t *testing.T) {
	for family, want := range map[string]string{
		"": "font.use.default", defaultFamily: "font.use.default", goMonoFamily: "font.use.bundled",
		dosFamily: "font.use.pxplus-ibm-vga8", "DejaVu Sans Mono": "font.use.dejavu-sans-mono",
	} {
		if got := FontCommandID(family); got != want {
			t.Errorf("%q has the command %q, want %q", family, got, want)
		}
	}
}
