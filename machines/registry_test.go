package machines

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/logs"
	"github.com/marrasen/kakel/remote"
)

// withDesk is a registry whose server list holds desk, and desk's ID.
func withDesk(t *testing.T) (*Registry, ID) {
	t.Helper()
	book, err := remote.LoadBook(filepath.Join(t.TempDir(), "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := book.Put(remote.Host{Name: "desk", Address: "desk.example"}, ""); err != nil {
		t.Fatal(err)
	}
	h, _ := book.Lookup("desk")
	return New(func() *remote.Book { return book }), ID(h.ID)
}

func TestMachinesAreNamedAndFoundByID(t *testing.T) {
	r, desk := withDesk(t)
	quick := r.NewQuick("me@typed.example", false)
	if again := r.NewQuick("me@typed.example", false); again != quick || !strings.HasPrefix(string(quick), "quick-") {
		t.Fatalf("a quick connection is %q, and again %q", quick, again)
	}
	far := FarID(desk, "k1")
	r.NameFar(desk, "k1", "db")
	for id, want := range map[ID]string{Local: "this computer", desk: "desk", quick: "me@typed.example", far: "db through desk", FarID(desk, "k2"): "k2 through desk"} {
		if got := r.Name(id); got != want {
			t.Errorf("%q is called %q, want %q", id, got, want)
		}
	}
	// Names become IDs, and IDs stay themselves.
	for name, want := range map[string]ID{"": Local, "This Computer": Local, "desk": desk, string(desk): desk, "me@typed.example": quick, string(quick): quick} {
		if got, ok := r.Find(name); !ok || got != want {
			t.Errorf("%q finds %q, %v, want %q", name, got, ok, want)
		}
	}
	if _, ok := r.Find("nowhere"); ok {
		t.Error("a name nothing has was found")
	}
	if window, key, ok := far.Far(); !ok || window != desk || key != "k1" || !far.Of(desk) || desk.Of(far) {
		t.Errorf("%q splits into %q, %q, %v", far, window, key, ok)
	}
}

// A kakel of the network is found by its name only when nothing else
// goes by it: a kakel named like a saved server or a quick connection
// does not take its place, and two kakels of one name are neither.
func TestAKakelsNameNeverHidesASavedServer(t *testing.T) {
	r, desk := withDesk(t)
	quick := r.NewQuick("typed.example", true)
	r.SetKakels(map[string]string{"d1": "desk", "d2": "typed.example", "d3": "attic", "d4": "twin", "d5": "Twin"})
	for name, want := range map[string]ID{"desk": desk, "typed.example": quick, "attic": NetID("d3"), "ATTIC": NetID("d3"), string(NetID("d4")): NetID("d4")} {
		if got, ok := r.Find(name); !ok || got != want {
			t.Errorf("%q finds %q, %v, want %q", name, got, ok, want)
		}
	}
	if got, ok := r.Find("twin"); ok {
		t.Errorf("two kakels called twin found %q", got)
	}
}

// Forget keeps what something still uses, and lets the rest go with
// its log.
func TestForgetLetsGoOfWhatNothingUses(t *testing.T) {
	r, desk := withDesk(t)
	kept := r.NewQuick("kept.example", false)
	idle := r.NewQuick("idle.example", false)
	dropped := r.NewQuick("dropped.example", false)
	r.At(idle).Log = logs.New(0, nil)
	r.At(dropped).Dropped = true
	r.Removed("old", "old server")
	r.NameFar(desk, "k1", "db")
	inUse := map[ID]bool{kept: true}
	gone := r.Forget(func(id ID) bool { return inUse[id] })
	if len(gone) != 2 || r.IsQuick(idle) || r.Get(idle).Log != nil {
		t.Fatalf("forgot %v; idle is quick %v, with log %v", gone, r.IsQuick(idle), r.Get(idle).Log)
	}
	if !r.IsQuick(kept) || !r.IsQuick(dropped) {
		t.Fatal("forgot a quick connection still used")
	}
	if r.Name("old") != "old" || r.Name(FarID(desk, "k1")) != "k1 through desk" {
		t.Fatalf("still named %q and %q", r.Name("old"), r.Name(FarID(desk, "k1")))
	}
	if _, ok := r.all[idle]; ok {
		t.Fatal("an empty record stays")
	}
}

// A machine beyond a connected window keeps its name while the window
// is connected.
func TestAFarNameLastsWhileItsWindowIsConnected(t *testing.T) {
	r, desk := withDesk(t)
	r.At(desk).Window = &Window{}
	r.NameFar(desk, "k1", "db")
	r.Forget(func(ID) bool { return false })
	if got := r.Name(FarID(desk, "k1")); got != "db through desk" {
		t.Fatalf("with its window connected, it is called %q", got)
	}
}

// Holding a connection counts its uses, and letting go counts them off
// until none are kept. One the user connected to stays open.
func TestHopUsesAreCountedAndLetGo(t *testing.T) {
	r, desk := withDesk(t)
	c := &remote.Conn{}
	r.At(desk).Conn = c
	r.Hold(c)
	r.Hold(c)
	if r.users[c] != 2 {
		t.Fatalf("held twice, it counts %d", r.users[c])
	}
	r.Release(c)
	r.Release(c)
	if len(r.users) != 0 || len(r.routes) != 0 || len(r.hops) != 0 {
		t.Fatalf("let go, it keeps users %v, routes %v, hops %v", r.users, r.routes, r.hops)
	}
}

// A password typed with a quick connection's address is kept for
// connecting again, out of its name, and goes with it.
func TestAQuickConnectionKeepsItsPasswordOutOfItsName(t *testing.T) {
	r := New(func() *remote.Book { return nil })
	id := r.NewQuick("me@host", false)
	r.SetQuickPassword(id, "s3cret")
	if got := r.QuickPassword(id); got != "s3cret" {
		t.Fatalf("QuickPassword = %q", got)
	}
	if again := r.NewQuick("me@host", false); again != id || r.QuickPassword(again) != "s3cret" {
		t.Fatalf("made again, %q has %q", again, r.QuickPassword(again))
	}
	for _, info := range r.Infos() {
		if strings.Contains(info.Name+info.Target, "s3cret") {
			t.Fatalf("listed as %+v", info)
		}
	}
}

// A saved server says how many connections go through it, whether it is
// connected for itself or only for them to go through.
func TestAJumpHostSaysWhatItCarries(t *testing.T) {
	r, desk := withDesk(t)
	info := func() Info {
		for _, i := range r.Infos() {
			if i.ID == desk {
				return i
			}
		}
		t.Fatal("desk is not listed")
		return Info{}
	}
	if i := info(); i.Carries != 0 || i.HopOnly {
		t.Fatalf("not connected, it carries %d, hop only %v", i.Carries, i.HopOnly)
	}
	hop := &remote.Conn{}
	r.hops[desk] = hop
	r.users[hop] = 2
	if i := info(); i.Carries != 2 || !i.HopOnly {
		t.Fatalf("connected to go through, it carries %d, hop only %v", i.Carries, i.HopOnly)
	}
	delete(r.hops, desk)
	own := &remote.Conn{}
	r.At(desk).Conn = own
	r.users[own] = 1
	if i := info(); i.Carries != 1 || i.HopOnly {
		t.Fatalf("connected for itself, it carries %d, hop only %v", i.Carries, i.HopOnly)
	}
}

// A machine a kakel of the network shows goes by the FarID of the kakel
// and its record, and is not a machine beyond a window.
func TestShownIDs(t *testing.T) {
	id := ShownID("dev1", "rec1")
	device, rec, ok := id.Shown()
	if !ok || device != "dev1" || rec != "rec1" {
		t.Fatalf("Shown() = %q, %q, %v", device, rec, ok)
	}
	if _, _, far := id.Far(); far {
		t.Fatal("a shown machine reads as one beyond a window")
	}
	if id.Of(NetID("dev1")) {
		t.Fatal("a shown machine reads as its kakel's own")
	}
	beyond := FarID(NetID("dev1"), "abc")
	if _, _, ok := beyond.Shown(); ok {
		t.Fatal("a machine beyond a kakel's window reads as shown")
	}
	if w, k, far := beyond.Far(); !far || w != NetID("dev1") || k != "abc" {
		t.Fatalf("Far() = %q, %q, %v", w, k, far)
	}
	// A window's machine with the mark, not a kakel of the network's:
	// still beyond that window.
	odd := FarID("saved1", "shown:x")
	if _, _, ok := odd.Shown(); ok {
		t.Fatal("a window's machine with the mark reads as shown")
	}
	if _, _, far := odd.Far(); !far {
		t.Fatal("a window's machine with the mark is not beyond it")
	}
}

// A kakel of the network keeps its name for what still names it once it is out of the network, and one whose name
// nobody knows is never called by its whole ID (#483).
func TestAKakelIsNeverCalledByItsID(t *testing.T) {
	r := New(func() *remote.Book { return nil })
	device := strings.Repeat("8c29d1f0", 4)
	id := NetID(device)
	if got := r.Name(id); got != "kakel 8c29d1f0" {
		t.Errorf("unknown, it is called %q", got)
	}
	r.SetKakels(map[string]string{device: "robin-laptop"})
	r.SetKakels(nil)
	if got := r.Name(id); got != "robin-laptop" || r.IsKakel(id) {
		t.Errorf("removed, it is called %q, a kakel: %v", got, r.IsKakel(id))
	}
	r.SetKakels(map[string]string{device: "robin-tower"})
	if got := r.Name(id); got != "robin-tower" {
		t.Errorf("back with another name, it is called %q", got)
	}
}
