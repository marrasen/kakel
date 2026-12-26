package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

// caseTypes are the types named by the cases of the first type switch in
// the function called name in file.
func caseTypes(t *testing.T, file *ast.File, name string) []string {
	t.Helper()
	var got []string
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != name {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.TypeSwitchStmt)
			if !ok || got != nil {
				return got == nil
			}
			got = []string{}
			for _, c := range sw.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					if id, ok := e.(*ast.Ident); ok {
						got = append(got, id.Name)
					}
				}
			}
			return false
		})
	}
	if got == nil {
		t.Fatalf("no type switch in %s", name)
	}
	slices.Sort(got)
	return got
}

// The pane predicts the count of the changes it sends from
// CountsAsSharingEdit: it must name exactly what handleSharing does and
// counts, or a page's controls flicker (too few) or stick (too many).
func TestCountsAsSharingEditIsHandleSharing(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "shares.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	counted, handled := caseTypes(t, file, "CountsAsSharingEdit"), caseTypes(t, file, "handleSharing")
	if !slices.Equal(counted, handled) {
		t.Fatalf("CountsAsSharingEdit names %v,\nhandleSharing does %v", counted, handled)
	}
	for _, in := range []any{ShowSharing{}, EditShare{}, NewShareLink{}, SetRelayVia{}, SetAgentKakel{}} {
		if !CountsAsSharingEdit(in) {
			t.Errorf("%T is not counted", in)
		}
	}
	for _, in := range []any{nil, StartServing{}, SetServeDefaults{}, DialogClosed{}, ShareThisWindow{}} {
		if CountsAsSharingEdit(in) {
			t.Errorf("%T is counted", in)
		}
	}
}

// Each change handleSharing takes counts once, worked or not, and what
// it does not take counts nothing.
func TestHandleSharingCountsOnce(t *testing.T) {
	a, _ := shareApp(t)
	for _, c := range []struct {
		in   any
		adds uint64
	}{
		{RenameShare{ID: "none", Name: "x"}, 1},
		{SharingRowShown{Pane: "none"}, 1},
		{SetRelayVia{ID: "none"}, 1},
		{SetServeDefaults{}, 0},
	} {
		was := a.st.Sharing.Edits
		a.handleSharing(c.in)
		if got := a.st.Sharing.Edits - was; got != c.adds {
			t.Errorf("%T added %d, want %d", c.in, got, c.adds)
		}
	}
}
