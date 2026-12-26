package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// sharingApp is a kakel in the network m, with its settings and server
// list in dir. Each app has a Member of its own, as a real kakel does: two on
// one sync at once, each in its own turns, and race (otherOnFolder).
func sharingApp(t *testing.T, m *netmember.Member, dir string) *app {
	t.Helper()
	if _, twice := sharedMembers.LoadOrStore(m, true); twice {
		t.Fatal("two apps are given one Member: give the second its own, with otherOnFolder")
	}
	t.Cleanup(func() { sharedMembers.Delete(m) })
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

// sharedMembers are the Members that sharingApp gave an app.
var sharedMembers sync.Map

// otherOnFolder is another kakel on the folder of m: the same network, with a
// Member of its own.
func otherOnFolder(t *testing.T, m *netmember.Member) *netmember.Member {
	t.Helper()
	other, err := netmember.Open(m.Dir)
	must(t, err)
	return other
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
// and kept on this computer only, it comes back to servers.json with all
// of it.
func TestASharedMachineGoesWithItsFolderAndProfiles(t *testing.T) {
	l := startNetLaptop(t)
	dirA := testhome.Dir(t)
	a := sharingApp(t, l.m, dirA)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example", User: "marcus", Identities: []string{"/keys/picard"}}, ""))
	must(t, a.book.Put(remote.Host{Name: "web", Address: "web.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.newMachineFolder(NewMachineFolder{ID: "f-work", Name: "Work", Machines: []machines.ID{machines.ID(picard.ID)}}))
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	must(t, a.settings.KeepTunnel(settings.SavedTunnel{Host: "picard", HostID: picard.ID, Kind: "local", Listen: "127.0.0.1:8080", Target: "localhost:80"}, 10))
	must(t, a.settings.PutServerShell(picard.ID, "p-htop"))
	// Its files open in /srv/www, one of its two locations.
	must(t, a.settings.EditLocations(func(l []settings.Favourite) ([]settings.Favourite, error) {
		return append(l, settings.Favourite{Machine: picard.ID, Path: "/srv/www", Name: "www"}, settings.Favourite{Machine: picard.ID, Path: "/var/log"}), nil
	}))
	must(t, a.settings.PutFilesDefault(picard.ID, FilesLocation+"/srv/www"))
	must(t, a.settings.PutLocationOrder(picard.ID, []string{FilesLocation + "/var/log", FilesLocation + "/srv/www", FilesFound + FoundHome}))
	a.showFavourites()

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
	if got := a.st.ServerShells[sh.ID]; got != "p-htop" {
		t.Errorf("its new terminal runs %q, want p-htop", got)
	}
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Errorf("here.json keeps the shell %q for shared picard, want p-htop", got)
	}
	if shells := a.settings.ServerShells(); len(shells) != 0 {
		t.Errorf("settings.json still keeps the shells %v; an older kakel refuses it over a shared one", shells)
	}
	// Where its files open and its locations went with it, out of
	// settings.json.
	if got := a.st.FilesDefault[sh.ID]; got != FilesLocation+"/srv/www" {
		t.Errorf("shared picard's files open at %q, want /srv/www", got)
	}
	if got := a.st.MachinePlaces(machines.ID(sh.ID)); len(got) != 3 || got[0].Path != "/var/log" || got[1].Name != "www" {
		t.Errorf("shared picard's places are %+v, want /var/log, www, Home", got)
	}
	if def, locs := a.settings.FilesDefault(), a.settings.Locations(); len(def) != 0 || len(locs) != 0 || len(a.settings.LocationOrder()) != 0 {
		t.Errorf("settings.json still keeps %v, %v, %v for picard; its record does", def, locs, a.settings.LocationOrder())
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

	// Another kakel of the network, a desktop with its copy of its own,
	// takes picard through the relay, in a folder called Work, with its
	// profile. (Two apps on one Member would each guard it with a lock
	// of their own.)
	b := netApp(t)
	dirB := testhome.Dir(t)
	sb, err := settings.Load(filepath.Join(dirB, "settings.json"))
	must(t, err)
	b.settings = sb
	bookB, err := remote.LoadBook(filepath.Join(dirB, "servers.json"))
	must(t, err)
	b.book = bookB
	l.joined(t, b, network.RoleAdmin, a)
	waitAll(t, "picard on the other kakel", func() bool { _, ok := sharedNamed(b, "picard"); return ok }, a, b)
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
	// Its files open in /srv/www there too, with its locations (S3).
	if got := b.st.FilesDefault[sh.ID]; got != FilesLocation+"/srv/www" {
		t.Errorf("on the other kakel picard's files open at %q, want /srv/www", got)
	}
	if got := b.st.MachinePlaces(machines.ID(sh.ID)); len(got) != 3 || got[0].Path != "/var/log" || got[1].Path != "/srv/www" {
		t.Errorf("on the other kakel picard's places are %+v", got)
	}
	// A location saved there is shared back, and the file manager's
	// goroutines read it.
	must(t, b.saveFavourite(SaveFavourite{Machine: machines.ID(sh.ID), Path: "/etc", Location: true}))
	waitAll(t, "the location written", func() bool { return b.netsh.writing == 0 }, a, b)
	if !slices.ContainsFunc(b.locationsNow(), func(f settings.Favourite) bool { return f.Machine == sh.ID && f.Path == "/etc" }) {
		t.Errorf("the other kakel's locations are %+v, want /etc on picard", b.locationsNow())
	}
	if locs := b.settings.Locations(); len(locs) != 0 {
		t.Errorf("the other kakel keeps %+v in settings.json; picard's record does", locs)
	}

	// Moved to another folder there, it moves here too.
	must(t, b.newMachineFolder(NewMachineFolder{ID: "f-home", Name: "Home"}))
	must(t, b.fileMachines(FileMachines{Machines: []machines.ID{machines.ID(sh.ID)}, Folder: "f-home"}))
	waitAll(t, "the move written", func() bool { return b.netsh.writing == 0 }, a, b)
	// This kakel keeps no socket on the relay in the test: it syncs,
	// again until the desktop's push is there, which goes after its
	// write is counted done.
	var syncing atomic.Bool
	last := time.Time{}
	waitAll(t, "picard moved to Home", func() bool {
		if time.Since(last) > 200*time.Millisecond && syncing.CompareAndSwap(false, true) {
			last = time.Now()
			go func() {
				defer syncing.Store(false)
				a.netRefresh(a.ctx, l.m, nil, 0)
			}()
		}
		return slices.Equal(folderPath(a.st.MachineFolders, a.st.MachineFolders.In[sh.ID]), []string{"Home"})
	}, a, b)
	waitAll(t, "the last sync", func() bool { return !syncing.Load() }, a, b)

	// Kept on this computer only: back in servers.json under a new ID,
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
	if got := a.settings.ServerShell(back.ID); got != "p-htop" {
		t.Errorf("picard kept here runs %q, want p-htop", got)
	}
	if got := a.settings.FilesDefault()[back.ID]; got != FilesLocation+"/srv/www" {
		t.Errorf("picard kept here opens its files at %q, want /srv/www", got)
	}
	if n := len(slices.DeleteFunc(a.settings.Locations(), func(f settings.Favourite) bool { return f.Machine != back.ID })); n != 3 {
		t.Errorf("picard kept here has %d locations in settings.json, want 3: %+v", n, a.settings.Locations())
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
	// An older kakel (v0.12.2-beta.30) refuses the whole file over a
	// server whose shell is not one of its profiles there (S1).
	var shells map[string]string
	strict("serverShells", &shells)
	for host, id := range shells {
		if !slices.ContainsFunc(profiles, func(p settings.Profile) bool { return p.ID == id && p.HostID == host }) {
			t.Errorf("settings.json says %s runs %q, not one of its profiles there: an older kakel refuses the file", host, id)
		}
	}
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
	a := sharingApp(t, l.m, testhome.Dir(t))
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

	b := sharingApp(t, otherOnFolder(t, l.m), testhome.Dir(t))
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
	a := sharingApp(t, l.m, testhome.Dir(t))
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
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example", User: "marcus"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	// The desktop has picard saved as its own, under another name, and
	// web. It reads the network itself: a may still be syncing its own.
	b := sharingApp(t, otherOnFolder(t, l.m), testhome.Dir(t))
	must(t, b.book.Put(remote.Host{Name: "pic", Address: "picard.example", User: "marcus", Port: 22}, ""))
	must(t, b.book.Put(remote.Host{Name: "web", Address: "web.example"}, ""))
	pic, _ := b.book.Lookup("pic")
	must(t, b.settings.KeepTunnel(settings.SavedTunnel{Host: "pic", HostID: pic.ID, Kind: "local", Listen: "127.0.0.1:2", Target: "x:2"}, 10))
	b.net.relays = map[string]*netRelayHere{"home": {reached: true, synced: true}}
	b.netsh.offer = "join"
	b.netReadShared()
	waitFor(t, b, "the offer", func() bool { return len(b.st.Asks) > 0 })
	q := b.st.Asks[0]
	if q.Title != "Share these with your computers?" || len(q.Ticks) != 2 || !strings.HasPrefix(q.Ticks[0], "Merge pic with the shared picard") ||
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

// settingsWontSave moves a's settings.json to a folder of its own that
// can't be written, as a full disk or a file Windows holds locked: it
// still reads, and every save fails.
func settingsWontSave(t *testing.T, a *app) {
	t.Helper()
	needLockedFolders(t)
	dir := filepath.Join(testhome.Dir(t), "locked")
	must(t, os.Mkdir(dir, 0o700))
	path := filepath.Join(dir, "settings.json")
	if raw, err := os.ReadFile(a.settings.Path()); err == nil {
		must(t, os.WriteFile(path, raw, 0o600))
	}
	s, err := settings.Load(path)
	must(t, err)
	a.settings = s
	must(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
}

// needLockedFolders skips the test where a folder can't be locked. A
// test calls it first, before it starts any kakel: a skip after that can
// race the kakel's own writes into its temp folders, which Windows then
// can't delete.
func needLockedFolders(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder that can't be written needs Unix permissions and a user who is not root")
	}
}

// failedNotice reports whether a said it failed, in a notice titled
// title.
func failedNotice(a *app, title string) bool {
	return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Kind == NoticeFailed && n.Title == title })
}

// A share whose settings won't save stops before the machine leaves
// servers.json: it stays on this computer only, with every reference to
// it, the records written for it are deleted, and the user is told.
func TestAShareThatCantSaveStaysHere(t *testing.T) {
	needLockedFolders(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.KeepTunnel(settings.SavedTunnel{Host: "picard", HostID: picard.ID, Kind: "local", Listen: "127.0.0.1:8080", Target: "localhost:80"}, 10))
	settingsWontSave(t, a)

	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "the share given up", func() bool { return failedNotice(a, "Couldn't share picard") && a.netsh.writing == 0 })
	if own, ok := a.book.LookupID(picard.ID); !ok || own.Name != "picard" {
		t.Fatalf("picard left servers.json: %+v, %v", own, ok)
	}
	if _, shared := sharedNamed(a, "picard"); shared {
		t.Error("picard is listed as shared")
	}
	if tun := a.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != picard.ID {
		t.Errorf("the tunnel is on %+v, want picard's own ID %s", tun, picard.ID)
	}
	waitFor(t, a, "the read after", func() bool { return !a.netsh.reading })
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	if len(snap.machines) != 0 {
		t.Errorf("the store still shares %+v", snap.machines)
	}
}

// Keep on this computer only, when settings won't save, deletes nothing: the
// machine stays shared, its record and profiles where they were, and no
// copy is left in servers.json.
func TestAKeepThatCantSaveStaysShared(t *testing.T) {
	needLockedFolders(t)
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")
	settingsWontSave(t, a)

	a.handle(KeepMachineHere{Machine: machines.ID(sh.ID)})
	if !failedNotice(a, "Couldn't keep picard on this computer only") {
		t.Fatalf("the notices are %+v", a.st.Notices)
	}
	if _, shared := sharedNamed(a, "picard"); !shared {
		t.Error("picard is no longer listed as shared")
	}
	if own := a.book.Own(); len(own) != 0 {
		t.Errorf("servers.json holds %+v", own)
	}
	if !slices.ContainsFunc(a.st.Profiles, func(p settings.Profile) bool { return p.ID == "p-htop" && p.HostID == sh.ID }) {
		t.Errorf("the profiles are %+v, want htop on shared picard", a.st.Profiles)
	}
	waitFor(t, a, "nothing written", func() bool { return a.netsh.writing == 0 && !a.netsh.reading })
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	if len(snap.machines) != 1 || len(snap.machines[0].Body.Profiles) != 1 {
		t.Errorf("the store shares %+v, want picard with its profile", snap.machines)
	}
}

// Two kakels that learn a host's key apart write one record, under the
// ID both derive, so Forget Host Key on All Kakels forgets it on all.
func TestTwoKakelsLearningAKeyKeepOneRecord(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	// The other kakel has read the machine, and no key.
	b := sharingApp(t, otherOnFolder(t, l.m), testhome.Dir(t))
	b.netReadShared()
	waitFor(t, b, "picard on the other kakel", func() bool { _, ok := sharedNamed(b, "picard"); return ok })

	key := func() ssh.PublicKey {
		pub, _, err := ed25519.GenerateKey(rand.Reader)
		must(t, err)
		k, err := ssh.NewPublicKey(pub)
		must(t, err)
		return k
	}
	a.netLearnKey("picard.example:22", key())
	b.netLearnKey("picard.example:22", key())
	waitFor(t, a, "a's key written", func() bool { return a.netsh.writing == 0 })
	waitFor(t, b, "b's key written", func() bool { return b.netsh.writing == 0 })
	a.net.mu.Lock()
	recs, _, err := l.m.Opened(network.KindHostKey)
	a.net.mu.Unlock()
	must(t, err)
	if len(recs) != 1 || recs[0].ID != hostKeyRec(l.m.Info.Network, "picard.example:22") {
		t.Fatalf("the store holds %d host key records, want one under the derived ID", len(recs))
	}

	a.netReadShared()
	waitFor(t, a, "the key read", func() bool { return len(sharedKeysOf{a}.Known("picard.example:22")) > 0 })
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

// A machine kept here under the name, user, address and port of a shared
// one, as a share that stopped half way leaves, is offered to merge into
// the shared one, once; merged, what this kakel keeps for it is the
// shared one's.
func TestATwinOfASharedMachineIsOfferedToMerge(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example", User: "marcus"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.KeepTunnel(settings.SavedTunnel{Host: "picard", HostID: picard.ID, Kind: "local", Listen: "127.0.0.1:8080", Target: "localhost:80"}, 10))
	// Its record written, and the kakel stopped before the rest.
	rec := network.NewID()
	body, err := json.Marshal(sharedBody{Name: "picard", Address: "picard.example", User: "marcus"})
	must(t, err)
	a.net.mu.Lock()
	must(t, l.m.WriteShared(rec, network.KindMachine, body))
	a.net.mu.Unlock()

	a.netReadShared()
	waitFor(t, a, "the offer", func() bool { return len(a.st.Asks) > 0 })
	q := a.st.Asks[0]
	if q.Title != "Merge these into the shared ones?" || len(q.Ticks) != 1 || !strings.HasPrefix(q.Ticks[0], "Merge picard") {
		t.Fatalf("the offer is %+v", q)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"yes"}})
	waitFor(t, a, "picard merged", func() bool { return len(a.book.Own()) == 0 && a.netsh.writing == 0 })
	if tun := a.settings.Tunnels(); len(tun) != 1 || tun[0].HostID != sharedID(rec) {
		t.Errorf("the tunnel is on %+v, want the shared picard %s", tun, sharedID(rec))
	}
	a.netReadShared()
	waitFor(t, a, "the read after", func() bool { return !a.netsh.reading })
	if len(a.st.Asks) != 0 {
		t.Errorf("asked again: %+v", a.st.Asks)
	}
}

// A server kakel keeps its own key files for a shared machine, with no
// new revision of its record; a change every kakel would see is refused.
func TestAServerKakelKeepsItsOwnKeyFiles(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")
	a.net.mu.Lock()
	before, _, err := l.m.Opened(network.KindMachine)
	a.net.mu.Unlock()
	must(t, err)

	a.net.info.Role = network.RoleServer
	keyed := sh
	keyed.Identities = []string{"/keys/picard"}
	must(t, a.book.Put(keyed, sh.Name))
	if got, _ := a.book.LookupID(sh.ID); !slices.Equal(got.Identities, keyed.Identities) {
		t.Errorf("picard signs in with %v, want its key file", got.Identities)
	}
	if got := readHere(l.m).Machines[sh.ID].Identities; !slices.Equal(got, keyed.Identities) {
		t.Errorf("here.json keeps %v for picard", got)
	}
	if a.netsh.writing != 0 {
		t.Error("a record write is on its way, with nothing shared changed")
	}
	a.net.mu.Lock()
	after, _, err := l.m.Opened(network.KindMachine)
	a.net.mu.Unlock()
	must(t, err)
	if len(after) != 1 || len(before) != 1 || after[0].Revision != before[0].Revision {
		t.Errorf("the record went from %+v to %+v; want no new revision", before, after)
	}

	moved := keyed
	moved.Address = "elsewhere.example"
	if err := a.book.Put(moved, sh.Name); !errors.Is(err, errSharedByAdmin) {
		t.Errorf("a server kakel moving picard got %v, want %v", err, errSharedByAdmin)
	}
}

// A machine in use when it is to be shared doesn't stop the others: it waits,
// also over a restart, is said to, and is shared once nothing uses it. One
// that is taken back meanwhile isn't.
func TestAMachineInUseIsSharedLater(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a := sharingApp(t, l.m, dir)
	a.netsh.read = true
	ids := map[string]machines.ID{}
	for _, name := range []string{"picard", "skylake", "web"} {
		must(t, a.book.Put(remote.Host{Name: name, Address: name + ".example"}, ""))
		h, _ := a.book.Lookup(name)
		ids[name] = machines.ID(h.ID)
	}
	a.st.Saved = a.book.Hosts()
	busy := func(a *app, name string, on bool) {
		var stop context.CancelFunc
		if on {
			stop = func() {}
		}
		a.machines.At(ids[name]).Dialing = stop
	}
	busy(a, "skylake", true)
	busy(a, "web", true)
	a.takeShareAnswer(shareAnswer{Share: []machines.ID{ids["skylake"], ids["picard"], ids["web"]}})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	if failedNotice(a, "Couldn't share") {
		t.Errorf("the share of machines in use is said to fail: %+v", a.st.Notices)
	}
	if w := a.st.Network.ShareWaits; len(w) != 2 || w[0].Name != "skylake" || w[1].Name != "web" {
		t.Fatalf("waiting: %+v", w)
	}
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Title == "skylake and web are shared later" }) {
		t.Errorf("nothing says that they wait: %+v", a.st.Notices)
	}
	a.publish()
	if a.netsh.writing != 0 || len(a.netsh.here.Waits) != 2 {
		t.Fatal("a machine is shared while it is used")
	}
	if got := readHere(l.m).Waits; len(got) != 2 {
		t.Errorf("here.json keeps %q", got)
	}

	// Taken back, web stays, though nothing uses it.
	a.handle(KeepMachineHere{Machine: ids["web"]})
	busy(a, "web", false)
	busy(a, "skylake", false)
	a.publish()
	waitFor(t, a, "skylake shared", func() bool { _, ok := sharedNamed(a, "skylake"); return ok && a.netsh.writing == 0 })
	a.publish()
	if _, ok := sharedNamed(a, "web"); ok || a.netsh.writing != 0 {
		t.Error("web is shared, though it was taken back")
	}
	if w := a.st.Network.ShareWaits; len(w) != 0 {
		t.Errorf("still waiting: %+v", w)
	}
}

// One of the machines whose name is taken doesn't stop the others.
func TestAMachineThatCantBeSharedStopsNoOther(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, testhome.Dir(t))
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.takeShareAnswer(shareAnswer{Share: []machines.ID{"gone", machines.ID(picard.ID)}})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok })
	a.shareOrWait([]machines.ID{"gone"})
	if !slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.Contains(n.Body, "Share with your computers in its gear") }) {
		t.Errorf("a failed share doesn't say how to try again: %+v", a.st.Notices)
	}
}
