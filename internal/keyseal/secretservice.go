//go:build linux || freebsd || openbsd || netbsd

package keyseal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"
)

// The keyring on Linux and the BSDs is the freedesktop Secret Service
// (GNOME Keyring, KWallet), on the session bus.
const (
	ssName       = "org.freedesktop.secrets"
	ssPath       = dbus.ObjectPath("/org/freedesktop/secrets")
	ssService    = "org.freedesktop.Secret.Service"
	ssCollection = "org.freedesktop.Secret.Collection"
	ssItem       = "org.freedesktop.Secret.Item"
	ssPrompt     = "org.freedesktop.Secret.Prompt"
)

// ssAsks is how long the keyring may take, a question to unlock it
// included.
const ssAsks = 2 * time.Minute

// ssSecret is a secret as the Secret Service passes it.
type ssSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

// busAddress is the session bus's address, "" when there is none. It
// never starts a bus: a server with none keeps its keys in a file.
func busAddress() string {
	if a := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); a != "" {
		return a
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		p := filepath.Join(d, "bus")
		if st, err := os.Stat(p); err == nil && st.Mode()&os.ModeSocket != 0 {
			return "unix:path=" + p
		}
	}
	return ""
}

// keyring is a session with the Secret Service.
type keyring struct {
	ctx     context.Context
	conn    *dbus.Conn
	session dbus.ObjectPath
}

// openKeyring starts a session, which sends secrets in the clear over
// the user's own bus, as libsecret does.
func openKeyring(ctx context.Context) (*keyring, error) {
	addr := busAddress()
	if addr == "" {
		return nil, errNoStore
	}
	conn, err := dbus.Connect(addr, dbus.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoStore, err)
	}
	k := &keyring{ctx: ctx, conn: conn}
	var out dbus.Variant
	if err := k.service().CallWithContext(ctx, ssService+".OpenSession", 0, "plain", dbus.MakeVariant("")).
		Store(&out, &k.session); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: %v", errNoStore, err)
	}
	return k, nil
}

func (k *keyring) close() { _ = k.conn.Close() }

func (k *keyring) service() dbus.BusObject { return k.conn.Object(ssName, ssPath) }

func attributes(id string) map[string]string {
	return map[string]string{"application": "kakel", "kakel-network-key": id}
}

// prompt shows the question the keyring asks, as to unlock it, and
// waits for the answer. "/" is no question.
func (k *keyring) prompt(p dbus.ObjectPath) error {
	if p == "/" || p == "" {
		return nil
	}
	ch := make(chan *dbus.Signal, 8)
	k.conn.Signal(ch)
	defer k.conn.RemoveSignal(ch)
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(p), dbus.WithMatchInterface(ssPrompt), dbus.WithMatchMember("Completed")}
	if err := k.conn.AddMatchSignalContext(k.ctx, match...); err != nil {
		return err
	}
	defer func() { _ = k.conn.RemoveMatchSignal(match...) }()
	if err := k.conn.Object(ssName, p).CallWithContext(k.ctx, ssPrompt+".Prompt", 0, "").Err; err != nil {
		return err
	}
	for {
		select {
		case <-k.ctx.Done():
			return k.ctx.Err()
		case s := <-ch:
			if s == nil || s.Path != p || s.Name != ssPrompt+".Completed" {
				continue
			}
			if len(s.Body) > 0 {
				if dismissed, ok := s.Body[0].(bool); ok && dismissed {
					return errors.New("the keyring's question was dismissed")
				}
			}
			return nil
		}
	}
}

// unlock unlocks the items or collections at paths, asking when the
// keyring asks.
func (k *keyring) unlock(paths []dbus.ObjectPath) error {
	var unlocked []dbus.ObjectPath
	var p dbus.ObjectPath
	if err := k.service().CallWithContext(k.ctx, ssService+".Unlock", 0, paths).Store(&unlocked, &p); err != nil {
		return err
	}
	return k.prompt(p)
}

// find lists the items kept for id, unlocked.
func (k *keyring) find(id string) ([]dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := k.service().CallWithContext(k.ctx, ssService+".SearchItems", 0, attributes(id)).Store(&unlocked, &locked); err != nil {
		return nil, err
	}
	if len(locked) > 0 {
		if err := k.unlock(locked); err != nil {
			return nil, err
		}
	}
	return append(unlocked, locked...), nil
}

// set keeps secret for id in the default collection, in place of one
// kept before.
func (k *keyring) set(id string, secret []byte) error {
	var coll dbus.ObjectPath
	if err := k.service().CallWithContext(k.ctx, ssService+".ReadAlias", 0, "default").Store(&coll); err != nil {
		return err
	}
	if coll == "/" || coll == "" {
		return fmt.Errorf("%w: the keyring has no default collection", errNoStore)
	}
	if err := k.unlock([]dbus.ObjectPath{coll}); err != nil {
		return err
	}
	props := map[string]dbus.Variant{
		ssItem + ".Label":      dbus.MakeVariant("kakel network key"),
		ssItem + ".Attributes": dbus.MakeVariant(attributes(id)),
	}
	s := ssSecret{Session: k.session, Parameters: []byte{}, Value: secret, ContentType: "application/octet-stream"}
	var item, p dbus.ObjectPath
	if err := k.conn.Object(ssName, coll).CallWithContext(k.ctx, ssCollection+".CreateItem", 0, props, s, true).
		Store(&item, &p); err != nil {
		return err
	}
	return k.prompt(p)
}

// get reads the secret kept for id.
func (k *keyring) get(id string) ([]byte, error) {
	items, err := k.find(id)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("no such entry")
	}
	var s ssSecret
	if err := k.conn.Object(ssName, items[0]).CallWithContext(k.ctx, ssItem+".GetSecret", 0, k.session).Store(&s); err != nil {
		return nil, err
	}
	return s.Value, nil
}

// del removes what is kept for id.
func (k *keyring) del(id string) error {
	items, err := k.find(id)
	if err != nil {
		return err
	}
	for _, it := range items {
		var p dbus.ObjectPath
		if err := k.conn.Object(ssName, it).CallWithContext(k.ctx, ssItem+".Delete", 0).Store(&p); err != nil {
			return err
		}
		if err := k.prompt(p); err != nil {
			return err
		}
	}
	return nil
}

// withKeyring runs f in a session with the keyring.
func withKeyring(f func(*keyring) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), ssAsks)
	defer cancel()
	k, err := openKeyring(ctx)
	if err != nil {
		return err
	}
	defer k.close()
	return f(k)
}

func setKey(id string, key []byte) error {
	return withKeyring(func(k *keyring) error { return k.set(id, key) })
}

func getKey(id string) (key []byte, err error) {
	err = withKeyring(func(k *keyring) error {
		key, err = k.get(id)
		return err
	})
	return key, err
}

func forgetKey(id string) error {
	return withKeyring(func(k *keyring) error { return k.del(id) })
}
