package look

import (
	"encoding/json"
	"testing"

	"github.com/marrasen/gunim/anim"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/themes"
)

// The theme editor's edits lie over the theme, and over what the panes
// wear, while Plain keeps the theme as it was. A value for a token gone
// is left out, and the rest still apply.
func TestEditsLieOverTheTheme(t *testing.T) {
	dark, _ := themes.Named(themes.Built(), "Dark")
	dark.Edits = json.RawMessage(`{"motion.caret": {"response": 0, "damping": 1}, "no.such.token": 3}`)
	got, err := Of(dark)
	if err != nil {
		t.Fatal(err)
	}
	jump := anim.Spring{Response: 0, Damping: 1}
	for name, th := range map[string]interface{ Value(string) (any, bool) }{"the theme": got.Theme, "the panes' theme": got.Content} {
		if v, ok := th.Value(widget.Caret.Key()); !ok || v != jump {
			t.Fatalf("in %s the cursor moves with %v", name, v)
		}
	}
	if _, ok := got.Plain.Value(widget.Caret.Key()); ok {
		t.Fatal("the theme without its edits has the edit")
	}
	if got.Theme.Name != "Dark" {
		t.Fatalf("edited, the theme is called %q", got.Theme.Name)
	}
}

// The theme editor's text size is the scale the words are drawn at, a
// theme's shape's own included, and a size saved before the editor set
// the scale still draws the words at that size: in a theme shaped
// larger, one shaped smaller, and one not shaped.
func TestTheEditorsTextSizeIsTheSizeDrawn(t *testing.T) {
	drawn := func(th theme.Theme) float32 { return widget.TextSize.Get(theme.NewLive(th)) }
	near := func(a, b float32) bool { return a-b < 0.01 && b-a < 0.01 }
	for name, shaped := range map[string]float32{"Marshmallow": 15, "Phosphor": 13, "Dark": TextBase} {
		src, _ := themes.Named(themes.Built(), name)
		plain, err := Of(src)
		if err != nil {
			t.Fatal(err)
		}
		// What the editor shows: the scale the theme sets, or none.
		scale := float32(1)
		if v, ok := plain.Plain.Value(theme.TextScale.Key()); ok {
			scale = v.(float32)
		}
		if got := drawn(plain.Theme); !near(got, shaped) || !near(scale*TextBase, got) {
			t.Fatalf("%s draws its words at %v, and the editor shows %v of %v", name, got, scale, TextBase)
		}
		// An old save of the size, and a save of the scale, both come
		// back as the scale, and draw the words at the size meant.
		for edits, want := range map[string]float32{`{"text.size": 16}`: 16, `{"text.scale": 1.25}`: 1.25 * TextBase} {
			src.Edits = json.RawMessage(edits)
			got, err := Of(src)
			if err != nil {
				t.Fatal(err)
			}
			if size := drawn(got.Theme); !near(size, want) {
				t.Fatalf("%s with %s draws its words at %v, want %v", name, edits, size, want)
			}
			if got.Edits.Has(widget.TextSize.Key()) {
				t.Fatalf("%s with %s keeps the text size among its edits", name, edits)
			}
			saved, err := theme.MarshalValues(got.Edits)
			if err != nil {
				t.Fatal(err)
			}
			src.Edits = saved
			again, err := Of(src)
			if err != nil {
				t.Fatal(err)
			}
			if size := drawn(again.Theme); !near(size, want) {
				t.Fatalf("%s saved again as %s draws its words at %v, want %v", name, saved, size, want)
			}
		}
	}
}
