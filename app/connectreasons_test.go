package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A server may be a friend's, a customer's or a borrowed account, and its owner sees each sign-in. kakel connects to one
// only when the user does, or ticked that it should. So each function that connects to a server is listed here with why.
//
// Before a line goes in: did the user click, press or type for this connection, or tick a box that says it is made? If
// not, it must not be made. Sharing a machine, syncing, and looking whether something is there are no reasons.

// connects are the functions that connect to a server, each other than the last by way of another.
var connects = map[string]bool{
	"connect": true, "connectThen": true, "connectLate": true, "dialAgain": true, "dialAgainHow": true, "dialInPlace": true,
	"dialThrough": true, "dialServerBack": true, "dialForFiles": true, "tryRejoin": true, "reconnectServer": true,
	"connectTunnelServers": true, "rejoinKept": true, "withFiles": true, "withFilesHow": true, "filesOn": true, "openThen": true,
	"connectMachine": true, "relayDialer": true,
	"remote.Connect": true, "remote.ConnectBy": true, "machines.DialFrom": true, "machines.DialFromBy": true,
}

// connectReasons are who may call them, by package and function.
var connectReasons = map[string]string{
	"app.Open":                   "an agent opens a pane; it refuses a machine that isn't connected",
	"app.askAboutTheOneOnItsWay": "the user connects again, and answers what to do",
	"app.backReach":              "the user's seat in a share, through the server they chose for it",
	"app.connect":                "goes on with what the user asked, for the function that called it",
	"app.connectLate":            "goes on with what the user asked, for the function that called it",
	"app.connectMachine":         "the user presses Connect",
	"app.connectThen":            "makes the connection, for the functions here",
	"app.connectTunnelServers":   "the user ticked Connect automatically on a tunnel",
	"app.copyDropped":            "the user drops files",
	"app.dialAgain":              "goes on with what the user asked, for the function that called it",
	"app.dialAgainHow":           "goes on with what the user asked, for the function that called it",
	"app.dialAs":                 "the user's own ssh asks for a tunnel, where they ticked Tunnels may connect servers",
	"app.dialForFiles":           "the user presses F5 in Files",
	"app.dialInPlace":            "goes on with what the user asked, for the function that called it",
	"app.dialKakel":              "goes on with what the user asked, for the function that called it",
	"app.dialServerBack":         "goes on with what the user asked, for the function that called it",
	"app.dialThrough":            "the server the user chose to reach a relay or a kakel through",
	"app.endSharePlace":          "a share the user ended is taken off the relay, through the server they chose",
	"app.farFolder":              "as startOn, once connected",
	"app.filePaneOn":             "the user opens files",
	"app.handImage":              "the user pastes an image",
	"app.handle":                 "an intent of the user's",
	"app.netOldKeysNext":         "the user presses Take off for the machine",
	"app.nextRejoin":             "as tryRejoin",
	"app.open":                   "the user opens a terminal",
	"app.openFileManager":        "the user opens files",
	"app.openFiles":              "the user opens files",
	"app.openFirst":              "the user started kakel with -ssh",
	"app.openFrom":               "another kakel opens a terminal on this computer itself",
	"app.openInWindowFrom":       "another kakel opens a terminal on this computer itself",
	"app.openOnHow":              "another kakel of the user's opens a terminal on a machine connected here",
	"app.openPath":               "the user clicks a path",
	"app.openTabsOf":             "tabs of a kakel, over its connection",
	"app.openThen":               "goes on with what the user asked, for the function that called it",
	"app.placeCommand":           "the user picks Connect on a place in Files",
	"app.reachJoined":            "the user joins a share",
	"app.reachWindow":            "the user connects to a kakel, or one of their own comes back, through the server they saved it behind",
	"app.reconnectAtStart":       "as rejoinKept",
	"app.reconnectKakels":        "as rejoinKept",
	"app.refreshAsked":           "the user presses F5 in Files",
	"app.rejoinKept":             "a kakel of the user's own, connected as kakel last ended",
	"app.rejoinSaved":            "as tryRejoin, once the user changed how it is reached",
	"app.rejoinSeen":             "as tryRejoin",
	"app.relayDialer":            "the server the user chose to reach the relay through",
	"app.reopenFiles":            "files open again over the connection there is: it returns where there is none",
	"app.run":                    "kakel starts: connectTunnelServers and reconnectAtStart",
	"app.runShare":               "the user shares, over a relay through the server they chose",
	"app.runSharePlace":          "the user shares, over a relay through the server they chose",
	"app.startAgainOr":           "the user starts an ended pane again; for an agent it refuses to connect",
	"app.startCommand":           "the user runs a command",
	"app.startFilesSlot":         "as startOn",
	"app.startKept":              "the user opens a window of their other kakel",
	"app.startOn":                "the user opens a layout, or ticked Open at start on it",
	"app.startServing":           "the user turned Everything on, over a relay through the server they chose",
	"app.stress":                 "the stress run, which only a developer starts, on this computer",
	"app.tellLeft":               "the user left a share, which hears it by the way they joined",
	"app.transferFiles":          "the user copies files between machines",
	"app.tryRejoin":              "the user ticked Connect automatically on a tunnel; otherwise a kakel of their own",
	"app.uploadDropped":          "the user drops files",
	"app.visitPlace":             "the user opens a place in Files",
	"app.withFilesHow":           "goes on with what the user asked, for the function that called it",
	"app.withFilesOr":            "goes on with what the user asked, for the function that called it",
	"app.wokeFor":                "as tryRejoin",
	"machines.DialFrom":          "goes on with what the user asked, for the function that called it",
	"machines.DialFromBy":        "dials for connectThen",
	"remote.StartShell":          "no part of kakel calls it",
}

func TestKakelConnectsToAServerOnlyForAReasonListed(t *testing.T) {
	found := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); path != ".." && (strings.HasPrefix(n, ".") || n == "testdata" || n == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range f.Decls {
			in := f.Name.Name + "."
			if fn, ok := decl.(*ast.FuncDecl); ok {
				in += fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				// Named at all, as one handed on is called elsewhere
				switch n := n.(type) {
				case *ast.SelectorExpr:
					on, _ := n.X.(*ast.Ident)
					if on != nil && connects[on.Name+"."+n.Sel.Name] || f.Name.Name == "app" && connects[n.Sel.Name] {
						found[in] = true
					}
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && connects[f.Name.Name+"."+id.Name] {
						found[in] = true
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range slices.Sorted(maps.Keys(found)) {
		if connectReasons[in] == "" {
			t.Errorf("%s connects to a server, and isn't listed with why the user asked for it", in)
		}
	}
	for in := range connectReasons {
		if !found[in] {
			t.Errorf("%s is listed, and connects to no server any more", in)
		}
	}
}
