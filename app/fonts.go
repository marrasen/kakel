package app

import (
	"fmt"
	"log"
	"math"
	"strings"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/text"

	"github.com/marrasen/kakel/fonts"
	"github.com/marrasen/kakel/glyph"
)

// The terminals' typeface: DejaVu Sans Mono, compiled in; Go Mono,
// compiled in too, the face kakel drew in before; the IBM VGA face,
// compiled in for the look of a DOS program; or a monospaced family
// installed on this machine, found by a scan as the window opens. The
// one picked from the Font menu is kept for next time.

// defaultFamily, goMonoFamily and dosFamily are what the Font menu
// calls the faces compiled in. Each is kept under its own name, and the
// empty name kept by a kakel that never had a font picked is the
// default.
const (
	defaultFamily = "DejaVu Sans Mono (bundled)"
	goMonoFamily  = "Go Mono (bundled)"
	dosFamily     = "PxPlus IBM VGA8"
)

// compiledFamilies are the faces compiled in, as the Font menu lists
// them first.
func compiledFamilies() []string { return []string{defaultFamily, goMonoFamily, dosFamily} }

// Font is the terminals' typeface as the window uses it.
type Font struct {
	// Name is the family, empty for DejaVu Sans Mono.
	Name string
	// Faces are its regular, bold, italic and bold italic faces; nil
	// ones are drawn from the regular face. gunim draws all nil in
	// DejaVu Sans Mono, but the faces compiled in are always set.
	Faces [4]*text.Face
}

// defaultFont is the terminals' typeface until another is picked.
func defaultFont() Font { return Font{Faces: styles(text.DejaVuMono)} }

// styles is a compiled-in family's four faces.
func styles(face func(bold, italic bool) *text.Face) [4]*text.Face {
	var faces [4]*text.Face
	for i := range faces {
		faces[i] = face(i&1 != 0, i&2 != 0)
	}
	return faces
}

// Intents for fonts.
type (
	// PickFont draws the terminals in the family Name, from the Font
	// menu; empty is DejaVu Sans Mono.
	PickFont struct{ Name string }
)

// scanFonts looks for the monospaced families installed here, off the
// program's goroutine: it takes a second or two.
func (a *app) scanFonts() {
	go func() {
		found, err := glyph.Monospaced()
		a.events <- func() {
			a.families = found
			a.st.Fonts = compiledFamilies()
			for _, f := range found {
				if !strings.EqualFold(f.Name, dosFamily) {
					a.st.Fonts = append(a.st.Fonts, f.Name)
				}
			}
			if err != nil {
				a.failed("Couldn't read some fonts", err.Error())
			}
			// A family on disk, named on the command line or picked last
			// time, can only be had now.
			if a.fixedFont != "" {
				if err := a.setFont(a.fixedFont); err != nil {
					a.failed("Couldn't draw in -font-family "+a.fixedFont, err.Error())
				}
			}
			a.useKeptFont(true)
		}
	}()
}

// useKeptFont draws in the face picked from the Font menu last time: a
// compiled-in one at once, one on disk once the fonts are found.
func (a *app) useKeptFont(found bool) {
	kept := a.keptFont
	if _, compiled := compiledIn(kept); kept == "" || !compiled && !found {
		return
	}
	a.keptFont = ""
	if !a.haveFont(kept) {
		log.Printf("the font %q picked last time is not here, so this window is in %s", kept, defaultFamily)
		return
	}
	if err := a.setFont(kept); err != nil {
		a.failed("Couldn't draw in the font picked last time", err.Error())
	}
}

// pickFont is the Font menu's route to setFont, kept for next time.
func (a *app) pickFont(name string) error {
	// A pick made before the fonts are found is not undone by the one
	// kept from last time.
	a.keptFont = ""
	if err := a.setFont(name); err != nil {
		return err
	}
	if a.settings != nil {
		if err := a.settings.PutFontFamily(name); err != nil {
			a.failed("Couldn't keep the font for next time", err.Error())
		}
	}
	return nil
}

// haveFont reports whether a family is here to draw in.
func (a *app) haveFont(name string) bool {
	if _, ok := compiledIn(name); ok {
		return true
	}
	_, ok := a.familyNamed(name)
	return ok
}

// familyNamed finds an installed family, whatever the case of the name.
func (a *app) familyNamed(name string) (glyph.Family, bool) {
	for _, f := range a.families {
		if strings.EqualFold(f.Name, name) {
			return f, true
		}
	}
	return glyph.Family{}, false
}

// compiledIn is the name a compiled-in face is kept under, and whether
// name is one: DejaVu Sans Mono answers to the empty name and to its
// menu line.
func compiledIn(name string) (string, bool) {
	switch {
	case name == "", strings.EqualFold(name, defaultFamily):
		return "", true
	case strings.EqualFold(name, goMonoFamily):
		return goMonoFamily, true
	case strings.EqualFold(name, dosFamily):
		return dosFamily, true
	}
	return "", false
}

// compiledFaces are the faces of a family compiled in, named as
// compiledIn settles it.
func compiledFaces(settled string) ([4]*text.Face, error) {
	switch settled {
	case goMonoFamily:
		return styles(text.GoMono), nil
	case dosFamily:
		return facesOf(glyph.Fonts{Regular: fonts.DOS})
	}
	return defaultFont().Faces, nil
}

// setFont draws the terminals in a family.
func (a *app) setFont(name string) error {
	var files glyph.Fonts
	settled, compiled := compiledIn(name)
	if compiled {
		name = settled
	} else {
		family, ok := a.familyNamed(name)
		if !ok {
			return fmt.Errorf("there is no font family %q here", name)
		}
		loaded, err := family.Load()
		if err != nil {
			return err
		}
		files, name = loaded, family.Name
	}
	if strings.EqualFold(name, a.st.Font.Name) {
		return nil
	}
	var faces [4]*text.Face
	var err error
	if compiled {
		faces, err = compiledFaces(name)
	} else {
		faces, err = facesOf(files)
	}
	if err != nil {
		return fmt.Errorf("font %q: %w", name, err)
	}
	a.st.Font = Font{Name: name, Faces: faces}
	return nil
}

// facesOf parses a family's files into faces, leaving nil the styles it
// has no file for.
func facesOf(files glyph.Fonts) ([4]*text.Face, error) {
	var faces [4]*text.Face
	for i, data := range [4][]byte{files.Regular, files.Bold, files.Italic, files.BoldItalic} {
		if data == nil {
			continue
		}
		face, err := parseFace(data, files.Index[i])
		if err != nil {
			return faces, err
		}
		faces[i] = face
	}
	return faces, nil
}

// parseFace reads one face: a font file, or the index'th face in a
// collection.
func parseFace(data []byte, index int) (*text.Face, error) {
	if face, err := text.Parse(data); err == nil && index == 0 {
		return face, nil
	}
	all, err := text.ParseCollection(data)
	if err != nil {
		return nil, err
	}
	if index >= len(all) {
		return nil, fmt.Errorf("the collection has %d faces, not %d", len(all), index+1)
	}
	return all[index], nil
}

// FontCommandID names the command that draws in a family, as gridterm
// names it: lowercase, with dashes for spaces, and Go Mono "bundled",
// so a shortcut kept for it still picks it. The default is "default".
func FontCommandID(family string) string {
	if settled, ok := compiledIn(family); ok && settled != dosFamily {
		if settled == "" {
			return "font.use.default"
		}
		return "font.use.bundled"
	}
	return "font.use." + strings.ToLower(strings.ReplaceAll(family, " ", "-"))
}

// openCols and openRows are the terminal a new window opens with.
const openCols, openRows = 80, 30

// frameW and frameH are the window around the terminal: the room
// round its cells, twice the default of the view's kakel.term.padding,
// and the title bar above, with the room a theme may leave under it.
const frameW, frameH = 12, 46

// firstSize is how big a new window opens: room for a terminal of
// openCols by openRows at font size, in the faces it will draw in, or
// in DejaVu Sans Mono, as gunim draws a grid with none.
func firstSize(size float32, faces [4]*text.Face) geom.Size {
	face := faces[0]
	if face == nil {
		face = text.DejaVuSansMono()
	}
	ascent, descent, gap := face.Metrics(size)
	_, advance, ok := face.Glyph('M', size)
	if !ok {
		advance = size * 0.6
	}
	w := float32(math.Round(float64(advance)))
	h := float32(math.Round(float64(ascent + descent + gap)))
	return geom.Sz(frameW+openCols*w, frameH+openRows*h)
}
