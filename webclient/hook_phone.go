//go:build js && wasm && demo

package main

import (
	"strings"
	"sync"
	"syscall/js"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/phoneconn"
)

// A build for the tests has window.kakelPhone on kakel's page on a phone, to
// ask what it shows, and the browser's public key, which the tests' computers
// let in. It tells nothing secret.
func init() {
	var mu sync.Mutex
	var now phoneconn.View
	var key string
	shownPhone = func(v phoneconn.View, c *phoneconn.Conns) {
		mu.Lock()
		defer mu.Unlock()
		now = v
		key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(c.PublicKey())))
	}
	js.Global().Set("kakelPhone", js.ValueOf(map[string]any{
		// view is each computer: its ID, its name and its state, and
		// whether the browser's key is kept.
		"view": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			out := []any{}
			for _, c := range now.Computers {
				out = append(out, map[string]any{"id": c.ID, "name": c.Name, "kind": c.State.Kind.String(), "open": c.Window != nil})
			}
			return map[string]any{"computers": out, "kept": now.KeyKept, "inSight": now.InSight}
		}),
		// key is the browser's public key, as an authorized_keys line.
		"key": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			defer mu.Unlock()
			return key
		}),
	}))
}
