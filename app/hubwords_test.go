package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// hubFiles are the files whose words are about your network: where
// your kakels and phones meet is the hub there, never a relay
// (WORDING.md, "Hub and relay"). They are read from app, where this
// test runs.
var hubFiles = []string{
	"net*.go",
	"hub*.go",
	"newhub.go",
	"recoverlist.go",
	"sheetlist.go",
	"../view/net*.go",
	"../view/newhub.go",
	"../view/kakelcards.go",
	"../netmember/*.go",
	"../network/*.go",
	"../relay/network*.go",
	"../relay/net*.go",
	"../relay/hub*.go",
	"../relay/wg*.go",
	"../relay/check.go",
	"../relay/claimline.go",
}

// hubParts are the parts of files that are about relays too, which say
// your network's words: the functions, methods (as type.method), types,
// constants and variables named.
var hubParts = map[string][]string{
	// The Sharing pane's Relays page lists the network's hubs apart.
	"../view/sharingsetup.go": {"netRelayRow", "netRelayRows", "netRelayCard", "newNetRelayCard", "netRelayCard.show"},
}

// relayCommand is the command and its flags, which keep their names:
// "kakel -relay -network-listen" is an older hub.
var relayCommand = regexp.MustCompile(`-relay\b(-pipe)?|-network-listen`)

// hubWordsKept are the words that must say relay where the hub is meant,
// as an older kakel compares them, each with why.
var hubWordsKept = map[string]string{
	// The WireGuard test page, which an older kakel's probe compares
	// whole. Only kakel's probes fetch it, through a test peer of their
	// own: no phone and no person sees it.
	"kakel's relay: this WireGuard tunnel works.\n": "an older kakel's probe compares it, and nobody reads it",
	// What a new older hub answers a first roster without its claim
	// token, which kakel -relay -check compares, also in an older kakel.
	// NetRefusedError shows it with hub.
	"a new relay takes its first roster with the claim token it printed;": "an older kakel's check compares it, and a person reads it with hub",
	// A salt: changed, every code made before would be lost.
	"kakel relay code v2\x00": "a salt, never shown",
	// The hub's certificate's name, which older kakels see.
	"kakel network relay": "the certificate's name, never shown",
	// A recovery sheet from an older kakel says Relay fingerprint, and
	// must still read.
	"relay fingerprint": "an older sheet's line",
	`(?i)\b(relay fingerprint|hub fingerprint|hub over tcp|hub address|recovery code|udp port|door key|your home|network|relay|code)[ \t]*:`: "reads an older sheet's lines",
}

// templateAction is a template's {{…}}, code and not words.
var templateAction = regexp.MustCompile(`\{\{[^}]*\}\}`)

// shownWords reports whether s may be read by a person: words with a
// space, or one word with a capital, as "Relays" or "Relay " and a
// number. One word in lower case is a key or a name in code.
func shownWords(s string) bool {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, " \t\n") {
		return true
	}
	r := []rune(s)
	return len(r) > 0 && unicode.IsUpper(r[0])
}

// declParts are decl's parts by the name hubParts knows each by: a
// function's, a method's as type.method, or a type's, constant's or
// variable's in a declaration of several.
func declParts(decl ast.Decl) map[string]ast.Node {
	out := map[string]ast.Node{}
	switch d := decl.(type) {
	case *ast.FuncDecl:
		name := d.Name.Name
		if d.Recv != nil && len(d.Recv.List) > 0 {
			t := d.Recv.List[0].Type
			if st, ok := t.(*ast.StarExpr); ok {
				t = st.X
			}
			if id, ok := t.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
		out[name] = d
	case *ast.GenDecl:
		for _, sp := range d.Specs {
			switch s := sp.(type) {
			case *ast.TypeSpec:
				out[s.Name.Name] = s
			case *ast.ValueSpec:
				for _, n := range s.Names {
					out[n.Name] = s
				}
			}
		}
	}
	return out
}

// relayWords are the strings in n that call the hub a relay.
func relayWords(n ast.Node) []*ast.BasicLit {
	var out []*ast.BasicLit
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec, *ast.Field:
			// An import path and a struct's field, with its tag, are code.
			return false
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(n.Value)
			if err != nil || !shownWords(s) {
				return true
			}
			if _, ok := hubWordsKept[s]; ok {
				return true
			}
			if said := relayCommand.ReplaceAllString(templateAction.ReplaceAllString(s, ""), ""); strings.Contains(strings.ToLower(said), "relay") {
				out = append(out, n)
			}
		}
		return true
	})
	return out
}

// TestTheNetworkSaysHubNeverRelay fails when a sentence about your
// network calls its hub a relay. A relay is the web server that shares
// windows with a browser, and nothing in a network needs one.
func TestTheNetworkSaysHubNeverRelay(t *testing.T) {
	fset := token.NewFileSet()
	seen := 0
	for _, glob := range hubFiles {
		paths, err := filepath.Glob(glob)
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == 0 {
			t.Fatalf("%s matches no file: hubFiles is out of date", glob)
		}
		for _, p := range paths {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			seen++
			for _, lit := range relayWords(f) {
				t.Errorf("%s: %s calls the hub a relay", fset.Position(lit.Pos()), lit.Value)
			}
		}
	}
	if seen < 50 {
		t.Fatalf("read %d files only: hubFiles is out of date", seen)
	}
	for p, names := range hubParts {
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		left := map[string]bool{}
		for _, n := range names {
			left[n] = true
		}
		for _, d := range f.Decls {
			for n, part := range declParts(d) {
				if left[n] {
					delete(left, n)
					for _, lit := range relayWords(part) {
						t.Errorf("%s: %s calls the hub a relay", fset.Position(lit.Pos()), lit.Value)
					}
				}
			}
		}
		for n := range left {
			t.Errorf("%s has no %s: hubParts is out of date", p, n)
		}
	}
}

// The test finds a hub called a relay in one word too, as a section's
// title or a row's name, and leaves keys and struct tags alone.
func TestHubWordsFindOneWord(t *testing.T) {
	src := `package x
type T struct{ A string ` + "`json:\"relay\"`" + ` }
var why = "relay"
func f() { section("Relays", "…"); which := "Relay " + n; _ = "First relay" }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, lit := range relayWords(f) {
		found = append(found, lit.Value)
	}
	if want := []string{`"Relays"`, `"Relay "`, `"First relay"`}; strings.Join(found, "|") != strings.Join(want, "|") {
		t.Errorf("found %s, want %s", found, want)
	}
}
