package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The program's goroutine alone takes what is sent to it. Full, as after a
// burst of news of the network, it must not wait for itself as it wakes.
func TestWakingWithTheQueueFullDoesNotWaitForItself(t *testing.T) {
	a := netApp(t)
	ran := 0
	for range cap(a.events) {
		a.events <- func() { ran++ }
	}
	done := make(chan struct{})
	go func() { a.netWake(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the program waits for itself")
	}
	waitFor(t, a, "what was asked before it", func() bool { return ran == cap(a.events) })
}

// onLoop are the functions that are called on the program's goroutine from
// outside the app, and runsOnLoop those that run the functions they are given
// there.
var (
	onLoop     = []string{"handle", "run", "settle", "publish", "handover"}
	runsOnLoop = map[string]bool{"toLoop": true, "post": true, "postAside": true, "askStays": true, "withSecrets": true}
)

// otherwise are the names of functions that the test below doesn't follow,
// each with why.
var otherwise = map[string]string{
	"postAside": "never waits",
	"Question":  "an asker's, called by who connects, on a goroutine of its own",
	"Open":      "the panes' and the windows', not the agents'",
	"say":       "what a step is given to say how it goes, not the agent offer's",
	"onApp":     "the agents'. It waits for an answer too, so on that goroutine no call would ever end",
	"post":      "looked for at each call",
	"toLoop":    "looked for at each call",
}

// waits is a function that may send to the program's goroutine and wait for
// room, and what it calls meanwhile.
type waits struct {
	sends []token.Pos
	calls []string
}

// Nothing that the program's goroutine runs sends to it in a way that waits,
// "a.events <- f", toLoop or post: with the queue full it would wait for itself
// for good. Such a place uses postAside, or a goroutine. Calls are followed by
// name, and a function given to another that isn't in runsOnLoop isn't
// followed.
func TestTheProgramsGoroutineNeverWaitsForItself(t *testing.T) {
	fs := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	funcs := map[string][]*waits{}
	var start []*waits
	var read func(n ast.Node, in *waits)
	read = func(n ast.Node, in *waits) {
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				// Whoever it is given to says where it runs.
				read(n.Body, &waits{})
				return false
			case *ast.GoStmt:
				if l, ok := n.Call.Fun.(*ast.FuncLit); ok {
					read(l.Body, &waits{})
				}
				for _, arg := range n.Call.Args {
					read(arg, in)
				}
				return false
			case *ast.SendStmt:
				if to, ok := n.Chan.(*ast.SelectorExpr); ok && to.Sel.Name == "events" {
					in.sends = append(in.sends, n.Pos())
					if l, ok := n.Value.(*ast.FuncLit); ok {
						f := &waits{}
						start = append(start, f)
						read(l.Body, f)
						return false
					}
				}
			case *ast.CallExpr:
				name := ""
				switch f := n.Fun.(type) {
				case *ast.Ident:
					name = f.Name
				case *ast.SelectorExpr:
					name = f.Sel.Name
				case *ast.FuncLit:
					read(f.Body, in)
				}
				if name == "toLoop" || name == "post" && len(n.Args) == 2 {
					in.sends = append(in.sends, n.Pos())
				}
				in.calls = append(in.calls, name)
				if s, ok := n.Fun.(*ast.SelectorExpr); ok {
					read(s.X, in)
				}
				for _, arg := range n.Args {
					if l, ok := arg.(*ast.FuncLit); ok && runsOnLoop[name] {
						f := &waits{}
						start = append(start, f)
						read(l.Body, f)
						continue
					}
					read(arg, in)
				}
				return false
			}
			return true
		})
	}
	for _, p := range files {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				w := &waits{}
				funcs[fn.Name.Name] = append(funcs[fn.Name.Name], w)
				read(fn.Body, w)
			}
		}
	}
	way := map[*waits]string{}
	for _, f := range start {
		way[f] = "what is sent to it"
	}
	for _, name := range onLoop {
		if len(funcs[name]) == 0 {
			t.Errorf("the app has no %s", name)
		}
		for _, f := range funcs[name] {
			way[f], start = name, append(start, f)
		}
	}
	for len(start) > 0 {
		f := start[0]
		start = start[1:]
		for _, at := range f.sends {
			t.Errorf("%v: waits for room in the queue on the goroutine that empties it (%s)", fs.Position(at), way[f])
		}
		for _, name := range f.calls {
			if otherwise[name] != "" {
				continue
			}
			for _, g := range funcs[name] {
				if way[g] == "" {
					way[g], start = fmt.Sprintf("%s, %s", way[f], name), append(start, g)
				}
			}
		}
	}
	if len(way) < 1000 {
		t.Errorf("only %d functions were followed", len(way))
	}
}
