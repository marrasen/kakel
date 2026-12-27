//go:build js && wasm && demo

package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"syscall/js"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/phoneconn"
	"github.com/marrasen/kakel/phoneview"
)

// A build for the tests has window.kakelPhone on kakel's page on a phone, to
// ask what it shows, and the browser's public key, which the tests' computers
// let in. It tells nothing secret. pin gives a PIN, as the person types one,
// and stream attaches a computer's first pane and reads it as screens too,
// counting what comes, as a page with a pane open does.
func init() {
	var mu sync.Mutex
	var now phoneconn.View
	var st phoneview.State
	var key string
	var conns *phoneconn.Conns
	var read, screens int
	var failed string
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if failed == "" {
			failed = err.Error()
		}
	}
	shownPhone = func(v phoneconn.View, c *phoneconn.Conns, s phoneview.State) {
		mu.Lock()
		defer mu.Unlock()
		now, conns, st = v, c, s
		key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(c.PublicKey())))
	}
	js.Global().Set("kakelPhone", js.ValueOf(map[string]any{
		// view is each computer: its ID, its name, its state and the tries
		// left before the lock it said, and whether the browser's key is
		// kept.
		"view": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			out := []any{}
			for _, c := range now.Computers {
				out = append(out, map[string]any{"id": c.ID, "name": c.Name, "kind": c.State.Kind.String(), "open": c.Window != nil, "wrong": c.State.Wrong, "tries": c.State.Tries})
			}
			term := map[string]any{}
			if st.Term != nil {
				term = map[string]any{"title": st.Term.Title, "says": st.Term.Says, "working": st.Term.Working, "key": st.Term.Key}
			}
			return map[string]any{"computers": out, "kept": now.KeyKept, "inSight": now.InSight,
				"screen": []string{"list", "pin", "unpaired"}[st.Screen], "pinSays": st.PIN.Says, "pinMode": int(st.PIN.Mode),
				"term": term, "paired": now.Paired}
		}),
		// key is the browser's public key, as an authorized_keys line.
		"key": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			return key
		}),
		// stream attaches the first pane of the computer id, and reads it
		// as screens too, until the connection ends.
		"stream": js.FuncOf(func(_ js.Value, args []js.Value) any {
			mu.Lock()
			c := conns
			mu.Unlock()
			if c == nil || len(args) != 1 {
				return nil
			}
			id := args[0].String()
			go func() {
				var w *phoneconn.Computer
				for _, k := range c.View().Computers {
					if k.ID == id && k.Window != nil && len(k.Opens) > 0 {
						w = &k
					}
				}
				if w == nil {
					fail(errors.New("nothing open to stream"))
					return
				}
				s, err := w.Window.Attach(w.Opens[0], 80, 24)
				if err != nil {
					fail(err)
					return
				}
				go func() {
					b := make([]byte, 32<<10)
					for {
						n, err := s.Read(b)
						mu.Lock()
						read += n
						mu.Unlock()
						if err != nil {
							return
						}
					}
				}()
				p, err := w.Window.Screens(context.Background(), w.Opens[0].ID)
				if err != nil {
					fail(err)
					return
				}
				b := make([]byte, 32<<10)
				for {
					n, scr, err := p.ReadScreen(b)
					mu.Lock()
					read += n
					if scr != nil {
						screens++
					}
					mu.Unlock()
					if err != nil {
						return
					}
				}
			}()
			return nil
		}),
		// streamed is what stream read: bytes, whole screens, and why it
		// failed, "" for not.
		"streamed": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			return map[string]any{"read": read, "screens": screens, "failed": failed}
		}),
		// pin gives the computers that ask for the PIN the one given.
		"pin": js.FuncOf(func(_ js.Value, args []js.Value) any {
			mu.Lock()
			c := conns
			mu.Unlock()
			if c != nil && len(args) == 1 {
				pin := args[0].String()
				go c.PIN(pin)
			}
			return nil
		}),
	}))
}
