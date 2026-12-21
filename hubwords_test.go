package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// hubFiles are the files whose words are about your network: where
// your kakels and phones meet is the hub there, never a relay
// (WORDING.md, "Hub and relay").
var hubFiles = []string{
	"app/net*.go",
	"view/network*.go",
	"view/netrecover*.go",
	"netmember/*.go",
	"network/*.go",
	"relay/network*.go",
	"relay/net*.go",
	"relay/hub*.go",
	"relay/wg*.go",
	"relay/check.go",
	"relay/claimline.go",
}

// relayCommand is the command and its flags, which keep their names:
// "kakel -relay -network-listen" is a hub on a server.
var relayCommand = regexp.MustCompile(`-relay\b(-pipe)?|-network-listen`)

// hubWordsKept are the words that must say relay where the hub is meant,
// as an older kakel compares them, each with why.
var hubWordsKept = map[string]string{
	// The WireGuard test page's title, which an older probe looks for.
	"kakel's relay: this WireGuard tunnel works.\n": "an older kakel's probe reads it",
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
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil || !strings.Contains(strings.TrimSpace(s), " ") {
					// A key, a tag or a name in code: nobody reads it.
					return true
				}
				if _, ok := hubWordsKept[s]; ok {
					return true
				}
				if said := relayCommand.ReplaceAllString(templateAction.ReplaceAllString(s, ""), ""); strings.Contains(strings.ToLower(said), "relay") {
					t.Errorf("%s: %q calls the hub a relay", fset.Position(lit.Pos()), s)
				}
				return true
			})
		}
	}
	if seen < 50 {
		t.Fatalf("read %d files only: hubFiles is out of date", seen)
	}
}
