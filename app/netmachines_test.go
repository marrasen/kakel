package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// sharingApp is a kakel in the network m, with its settings and server
// list in dir.
func sharingApp(t *testing.T, m *netmember.Member, dir string) *app {
	t.Helper()
	a := netApp(t)
	s, err := settings.Load(filepath.Join(dir, "settings.json"))
	must(t, err)
	a.settings = s
	book, err := remote.LoadBook(filepath.Join(dir, "servers.json"))
	must(t, err)
	a.book = book
	a.st.Saved = book.Hosts()
	a.net.m, a.net.info = m, m.Info
	a.net.cur.Store(m)
	return a
}

// sharedNamed is the shared machine called name in a's server list.
func sharedNamed(a *app, name string) (remote.Host, bool) {
	for _, h := range a.book.Shared() {
		if h.Name == name {
			return h, true
		}
	}
	return remote.Host{}, false
}

// Sharing a machine gives it a new ID, moves its folder and profiles
// into its record and every other reference to the new ID, and takes it
// out of servers.json. Another kakel reading the store has it in the
// same folder, with its profile; an older kakel still reads both files;
// and kept on this kakel only, it comes back to servers.json with all
// of it.
func TestASharedMachineGoesWithItsFolderAndProfiles(t *testing.T) {
	l := startNetLaptop(t)
	dirA := t.TempDir()
	a := sharingApp(t, l.m, dirA)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example", User: "marcus", Identities: []string{"/keys/picard"}}, ""))
	must(t, a.book.Put(remote.Host{Name: "web", Address: "web.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.newMachineFolder(NewMachineFolder{ID: "f-work", Name: "Work", Machines: []machines.ID{machines.ID(picard.ID)}}))
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	must(t, a.settings.KeepTunnel(settings.SavedTunnel{Host: "picard", HostID: picard.ID, Kind: "local", Listen: "127.0.0.1:8080", Target: "localhost:80"}, 10))
	must(t, a.settings.PutServerShell(picard.ID, "p-htop"))

	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool {
		_, shared := sharedNamed(a, "picard")
		_, own := a.book.Lookup("picard")
		return shared && own && len(a.book.Own()) == 1
	})
	sh, _ := sharedNamed(a, "picard")
	if !remote.IsShared(sh.ID) || sh.ID == picard.ID {
		t.Fatalf("shared picard has the ID %q, want a new shared one", sh.ID)
	}
	if !slices.Equal(sh.Identities, []string{"/keys/picard"}) {
		t.Errorf("shared picard signs in with %v here, want its key file kept on this kakel", sh.Identities)
	}
	if tun := a.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != sh.ID {
		t.Errorf("the tunnel is on %+v, want the new ID %s", tun, sh.ID)
	}
	if got := a.settings.ServerShell(sh.ID); got != "p-htop" {
		t.Errorf("its new terminal runs %q, want p-htop", got)
	}
	for _, p := range a.settings.Profiles() {
		if p.HostID == sh.ID || p.HostID == picard.ID {
			t.Errorf("settings.json still holds the profile %+v; it belongs in the record", p)
		}
	}
	if !slices.ContainsFunc(a.st.Profiles, func(p settings.Profile) bool { return p.ID == "p-htop" && p.HostID == sh.ID }) {
		t.Errorf("the profiles are %+v, want htop on shared picard", a.st.Profiles)
	}
	if in := a.st.MachineFolders.In[sh.ID]; in != "f-work" {
		t.Errorf("shared picard is in the folder %q, want f-work", in)
	}
	if in, kept := a.settings.MachineFolders().In[sh.ID]; kept {
		t.Errorf("settings.json files shared picard in %q; its record says its folder", in)
	}
	raw, err := os.ReadFile(filepath.Join(dirA, "servers.json"))
	must(t, err)
	if bytes.Contains(raw, []byte("picard")) {
		t.Errorf("servers.json still names picard:\n%s", raw)
	}

	t.Run("an older kakel reads both files", func(t *testing.T) {
		olderReads(t, dirA)
	})

	// Another kakel of the network, reading the same store, has picard,
	// in a folder called Work, with its profile. (It reads this kakel's
	// here.json too, as the test gives both one folder, so its key file
	// is not checked.)
	b := sharingApp(t, l.m, t.TempDir())
	b.netReadShared()
	waitFor(t, b, "picard on the other kakel", func() bool { _, ok := sharedNamed(b, "picard"); return ok })
	bh, _ := sharedNamed(b, "picard")
	if bh.ID != sh.ID || bh.Address != "picard.example" || bh.User != "marcus" {
		t.Errorf("the other kakel has picard as %+v", bh)
	}
	if path := folderPath(b.st.MachineFolders, b.st.MachineFolders.In[sh.ID]); !slices.Equal(path, []string{"Work"}) {
		t.Errorf("the other kakel files picard in %v, want Work", path)
	}
	if !slices.ContainsFunc(b.st.Profiles, func(p settings.Profile) bool { return p.Name == "htop" && p.HostID == sh.ID }) {
		t.Errorf("the other kakel's profiles are %+v, want htop on picard", b.st.Profiles)
	}

	// Moved to another folder there, it moves here too.
	must(t, b.newMachineFolder(NewMachineFolder{ID: "f-home", Name: "Home"}))
	must(t, b.fileMachines(FileMachines{Machines: []machines.ID{machines.ID(sh.ID)}, Folder: "f-home"}))
	waitFor(t, b, "the move written", func() bool { return b.netsh.writing == 0 })
	a.netReadShared()
	waitFor(t, a, "picard moved to Home", func() bool {
		return slices.Equal(folderPath(a.st.MachineFolders, a.st.MachineFolders.In[sh.ID]), []string{"Home"})
	})

	// Kept on this kakel only: back in servers.json under a new ID,
	// with its profile, folder and tunnel, and gone from the store.
	a.handle(KeepMachineHere{Machine: machines.ID(sh.ID)})
	waitFor(t, a, "picard kept here", func() bool {
		_, shared := sharedNamed(a, "picard")
		return !shared && a.netsh.writing == 0
	})
	back, ok := a.book.Lookup("picard")
	if !ok || remote.IsShared(back.ID) || back.ID == picard.ID {
		t.Fatalf("picard kept here is %+v, %v", back, ok)
	}
	if tun := a.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != back.ID {
		t.Errorf("the tunnel is on %+v, want %s", tun, back.ID)
	}
	if !slices.ContainsFunc(a.settings.Profiles(), func(p settings.Profile) bool { return p.Name == "htop" && p.HostID == back.ID }) {
		t.Errorf("settings.json's profiles are %+v, want htop on picard", a.settings.Profiles())
	}
	if path := folderPath(a.settings.MachineFolders(), a.settings.MachineFolders().In[back.ID]); !slices.Equal(path, []string{"Home"}) {
		t.Errorf("picard kept here is in %v, want Home", path)
	}
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	if len(snap.machines) != 0 {
		t.Errorf("the store still shares %+v", snap.machines)
	}
}

// olderHost is remote.Host as kakel read it before shared machines
// (main 3424f922), to read servers.json as an older kakel does: no field
// it doesn't know.
type olderHost struct {
	Name         string   `json:"name"`
	ID           string   `json:"id,omitempty"`
	Address      string   `json:"address"`
	Port         int      `json:"port,omitempty"`
	User         string   `json:"user,omitempty"`
	Via          string   `json:"via,omitempty"`
	Identities   []string `json:"identities,omitempty"`
	Term         string   `json:"term,omitempty"`
	Folders      []string `json:"folders,omitempty"`
	Setup        bool     `json:"shellSetup,omitempty"`
	ForwardAgent bool     `json:"forwardAgent,omitempty"`
	Window       bool     `json:"window,omitempty"`
	Code         string   `json:"code,omitempty"`
}

// olderReads reads servers.json and settings.json in dir as a kakel from
// before shared machines does: servers.json strictly, with each Via
// naming a server in the file; and in settings.json, the settings this
// issue touches, strictly, as settings.json refuses an unknown field
// inside a setting.
func olderReads(t *testing.T, dir string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "servers.json"))
	must(t, err)
	var book struct {
		Version int         `json:"version"`
		Servers []olderHost `json:"servers"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&book); err != nil {
		t.Fatalf("an older kakel can't read servers.json: %v\n%s", err, raw)
	}
	if book.Version != 2 {
		t.Errorf("servers.json is version %d; an older kakel reads 2", book.Version)
	}
	for _, h := range book.Servers {
		if remote.IsShared(h.ID) || strings.HasPrefix(h.Via, remote.SharedPrefix) || strings.HasPrefix(h.Via, remote.KakelViaPrefix) {
			t.Errorf("servers.json holds %+v, which an older kakel can't follow", h)
		}
		if h.Via != "" && !slices.ContainsFunc(book.Servers, func(o olderHost) bool { return o.ID == h.Via }) {
			t.Errorf("%s goes through %q, not in servers.json", h.Name, h.Via)
		}
	}
	raw, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	must(t, err)
	var top map[string]json.RawMessage
	must(t, json.Unmarshal(raw, &top))
	strict := func(key string, v any) {
		if top[key] == nil {
			return
		}
		dec := json.NewDecoder(bytes.NewReader(top[key]))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			t.Errorf("an older kakel can't read %s in settings.json: %v", key, err)
		}
	}
	var folders struct {
		Folders []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Parent string `json:"parent,omitempty"`
		} `json:"folders,omitempty"`
		In     map[string]string `json:"in,omitempty"`
		Size   map[string]string `json:"size,omitempty"`
		Shut   []string          `json:"shut,omitempty"`
		Picked string            `json:"picked,omitempty"`
	}
	strict("machineFolders", &folders)
	for server, in := range folders.In {
		if !slices.ContainsFunc(folders.Folders, func(d struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Parent string `json:"parent,omitempty"`
		}) bool {
			return d.ID == in
		}) {
			t.Errorf("settings.json files %s in %q, which is not there", server, in)
		}
	}
	var profiles []settings.Profile
	strict("profiles", &profiles)
	var tunnels []settings.SavedTunnel
	strict("tunnels", &tunnels)
	if _, err := settings.Load(filepath.Join(dir, "settings.json")); err != nil {
		t.Errorf("settings.json doesn't load: %v", err)
	}
}

// A host key learned on one kakel for a shared machine is known on all:
// the other kakel takes it with no question, and refuses a changed one.
func TestASharedHostKeyIsKnownOnEveryKakel(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, t.TempDir())
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	key := func() ssh.PublicKey {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		k, err := ssh.NewPublicKey(pub)
		must(t, err)
		return k
	}
	host, changed := key(), key()
	cfg := a.hostConfig(sh)
	if cfg.SharedKeys == nil {
		t.Fatal("a dial to a shared machine is given no shared host keys")
	}
	cfg.SharedKeys.Learned("picard.example:22", host)
	waitFor(t, a, "the key kept", func() bool { return len(sharedKeysOf{a}.Known("picard.example:22")) == 1 && a.netsh.writing == 0 })

	b := sharingApp(t, l.m, t.TempDir())
	b.netReadShared()
	waitFor(t, b, "the key on the other kakel", func() bool { return len(sharedKeysOf{b}.Known("picard.example:22")) == 1 })
	got := sharedKeysOf{b}.Known("picard.example:22")[0]
	if !bytes.Equal(got.Marshal(), host.Marshal()) {
		t.Errorf("the other kakel knows %s, want %s", ssh.FingerprintSHA256(got), ssh.FingerprintSHA256(host))
	}
	if changed.Type() != host.Type() {
		t.Fatal("the keys differ in type")
	}

	// Forgotten, it is learned again on the next connection.
	must(t, a.forgetSharedHostKey(machines.ID(sh.ID)))
	waitFor(t, a, "the key forgotten", func() bool { return a.netsh.writing == 0 })
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	if len(snap.keys) != 0 {
		t.Errorf("the store still keeps %+v", snap.keys)
	}
}

// Sharing a machine takes along what it goes through, and what goes
// through it, as a shared machine is reached only through a shared one
// and one of this kakel's own never through a shared one.
func TestShareGroupTakesTheRoute(t *testing.T) {
	own := []remote.Host{
		{ID: "a", Name: "jump"},
		{ID: "b", Name: "picard", Via: "a"},
		{ID: "c", Name: "inner", Via: "b"},
		{ID: "d", Name: "web"},
	}
	var got []string
	for _, h := range shareGroup(own, []machines.ID{"b"}) {
		got = append(got, h.Name)
	}
	if !slices.Equal(got, []string{"jump", "picard", "inner"}) {
		t.Errorf("sharing picard shares %v, want jump, picard, inner in that order", got)
	}
}

// Only an admin kakel shares a machine; a server kakel is told so.
func TestAServerKakelDoesNotShare(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, t.TempDir())
	a.net.info.Role = network.RoleServer
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	if err := a.shareMachines([]machines.ID{machines.ID(picard.ID)}); err == nil || err != errSharedByAdmin {
		t.Errorf("a server kakel sharing got %v, want %v", err, errSharedByAdmin)
	}
}

// Made or joined, a network offers to share this kakel's machines, each
// ticked; on a join, one the network shares already, with its user,
// address and port, is offered to merge instead.
func TestJoiningOffersToShareAndMerge(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, t.TempDir())
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example", User: "marcus"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	// The desktop has picard saved as its own, under another name, and
	// web.
	b := sharingApp(t, l.m, t.TempDir())
	must(t, b.book.Put(remote.Host{Name: "pic", Address: "picard.example", User: "marcus", Port: 22}, ""))
	must(t, b.book.Put(remote.Host{Name: "web", Address: "web.example"}, ""))
	pic, _ := b.book.Lookup("pic")
	must(t, b.settings.KeepTunnel(settings.SavedTunnel{Host: "pic", HostID: pic.ID, Kind: "local", Listen: "127.0.0.1:2", Target: "x:2"}, 10))
	b.net.synced = true
	b.netsh.offer = "join"
	b.netReadShared()
	waitFor(t, b, "the offer", func() bool { return len(b.st.Asks) > 0 })
	q := b.st.Asks[0]
	if q.Title != "Share these with your kakels?" || len(q.Ticks) != 2 || !strings.HasPrefix(q.Ticks[0], "Merge pic with the shared picard") ||
		!strings.HasPrefix(q.Ticks[1], "Share web") || !q.Ticked[0] || !q.Ticked[1] {
		t.Fatalf("the offer is %+v", q)
	}
	b.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"yes", "yes"}})
	waitFor(t, b, "pic merged and web shared", func() bool {
		_, web := sharedNamed(b, "web")
		return len(b.book.Own()) == 0 && web && b.netsh.writing == 0
	})
	if tun := b.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != sh.ID {
		t.Errorf("the desktop's tunnel is on %+v, want the shared picard %s", tun, sh.ID)
	}
}
