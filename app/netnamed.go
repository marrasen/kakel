package app

import (
	"context"
	"crypto/ed25519"
	"log"
	"maps"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// What a kakel of the network is called, wherever this one names it: as on its card. A kakel's name comes in a record
// of its own, so a kakel just let in may be heard of a moment before its name is. What is on the screen takes the name
// as it comes. A notice is said once and never changes, so it waits for the name, for nameWait at most.

// nameWait is how long what names a kakel waits for its name; a variable so a test can change it.
var nameWait = 15 * time.Second

// namesWaited is what waits for the names of the kakels ids. over says it has waited long enough, and news that it is
// the network's, which is said in the order it happened: it waits for the news before it too.
type namesWaited struct {
	ids        []string
	say        func()
	timer      *time.Timer
	over, news bool
}

// onceNamed runs say once the names of the kakels ids are known: now where they are, as they come, or after nameWait,
// with the words for a kakel whose name isn't known. An ID that is "" is no kakel.
func (a *app) onceNamed(ids []string, say func()) { a.waitNamed(&namesWaited{ids: ids, say: say}) }

// newsOnceNamed is onceNamed for news of the network, said after the news before it. It reports whether it waits.
func (a *app) newsOnceNamed(ids []string, say func()) bool {
	return a.waitNamed(&namesWaited{ids: ids, say: say, news: true})
}

// waitNamed has w said now, or once it can be, and reports whether it waits.
func (a *app) waitNamed(w *namesWaited) bool {
	if a.named(w.ids) && (!w.news || !slices.ContainsFunc(a.net.unnamed, func(o *namesWaited) bool { return o.news })) {
		w.say()
		return false
	}
	w.timer = time.AfterFunc(nameWait, func() {
		a.toLoop(func() {
			w.over = true
			a.sayNamed(false)
		})
	})
	a.net.unnamed = append(a.net.unnamed, w)
	return true
}

// named reports whether the names of all the kakels ids are known.
func (a *app) named(ids []string) bool {
	return !slices.ContainsFunc(ids, func(id string) bool { return id != "" && a.newsName(id) == "" })
}

// sayNamed says what waited for names that are known now, or long enough, or all of it, in the order it came.
func (a *app) sayNamed(all bool) {
	var now []*namesWaited
	held := false
	a.net.unnamed = slices.DeleteFunc(a.net.unnamed, func(w *namesWaited) bool {
		if !all && (w.news && held || !w.over && !a.named(w.ids)) {
			held = held || w.news
			return false
		}
		w.timer.Stop()
		now = append(now, w)
		return true
	})
	for _, w := range now {
		w.say()
	}
}

// nameOnceKnown is what the kakel device is called, waited for as onceNamed does, for the server's goroutines.
func (a *app) nameOnceKnown(ctx context.Context, device string) string {
	named := make(chan string, 1)
	a.toLoop(func() { a.onceNamed([]string{device}, func() { named <- a.kakelCalled(device) }) })
	select {
	case name := <-named:
		return name
	case <-ctx.Done():
	case <-a.ctx.Done():
	}
	return netmember.Nameless(device)
}

// namesHeard has everything that names the kakels of the network name them as they are called now, once a name came
// or changed, and says what waited for one.
func (a *app) namesHeard() {
	now := map[string]string{}
	if r := a.net.roster; r != nil {
		for _, d := range r.Devices {
			now[d.ID] = a.newsName(d.ID)
		}
	}
	if len(now) > 0 && !maps.Equal(now, a.net.called) {
		a.net.called = now
		for i, p := range a.st.Panes {
			if p.Kind == KindLog && p.Machine.IsNetKakel() {
				a.st.Panes[i].Title = connectingTitle(a.machines.Name(p.Machine))
			}
		}
		if a.serving.server != nil {
			a.applyAllowed()
		} else {
			a.netBorrowers()
		}
		a.showServing()
		a.showNetwork()
		a.showWindows()
	}
	a.sayNamed(false)
}

// connectingTitle is the title of the pane with the log of a connection to the machine called name.
func connectingTitle(name string) string { return "Connecting to " + name }

// deviceOfKey is the ID of the kakel whose device key is key, "" for a key of another kind.
func deviceOfKey(key ssh.PublicKey) string {
	if c, ok := key.(ssh.CryptoPublicKey); ok {
		if pub, ok := c.CryptoPublicKey().(ed25519.PublicKey); ok {
			return network.DeviceID(pub)
		}
	}
	return ""
}

// clientKakel is the kakel of the network that client c is, by its key, "" for any other: one let in by the list of
// keys, and a guest of a share.
func (a *app) clientKakel(c *serve.Client) string {
	if c.Key() == nil || c.Share() != "" {
		return ""
	}
	id := deviceOfKey(c.Key())
	if r := a.net.roster; r != nil && id != "" {
		if _, in := r.Device(id); in {
			return id
		}
	}
	if a.net.gone[id] != "" {
		return id
	}
	return ""
}

// clientCalled is what client c is called now: a kakel of the network as on its card, and any other by its key.
func (a *app) clientCalled(c *serve.Client) string {
	if c.Phone.ID != "" && a.net.m != nil {
		// A phone's browser, by the phone's name as known now.
		return phoneName(a.net.m, c.Phone.ID)
	}
	if id := a.clientKakel(c); id != "" {
		return oneLine(a.kakelCalled(id))
	}
	return oneLine(c.Name)
}

// clientListed is clientCalled for a list, or at the start of a sentence.
func (a *app) clientListed(c *serve.Client) string {
	if c.Phone.ID != "" && a.net.m != nil {
		return phoneName(a.net.m, c.Phone.ID)
	}
	if id := a.clientKakel(c); id != "" {
		return oneLine(a.kakelListed(id))
	}
	return oneLine(c.Name)
}

// clientFrom is where client c came from, for a person: one through the network's hub has no address of its own.
func (a *app) clientFrom(c *serve.Client) string {
	if c.Phone.ID != "" || c.Key() != nil && c.Addr == deviceOfKey(c.Key()) {
		return "your network"
	}
	return c.Addr
}

// saysWaiting says what waits for names with the words it has, as kakel ends: in the Window Log, as nobody may see its
// notice any more. News of the network said so isn't noted as told, and is told again as kakel next starts.
func (a *app) saysWaiting() {
	a.net.ending = true
	if n := len(a.net.unnamed); n > 0 {
		log.Printf("network: %d notices still waited for a name", n)
	}
	a.sayNamed(true)
}
