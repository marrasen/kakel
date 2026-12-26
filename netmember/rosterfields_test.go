package netmember

import (
	"crypto/ed25519"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// untold are the fields of a roster that may differ without a row in the
// sheet's list, a notice or a line in the log, each with why that hides
// nothing. A field that isn't here must have all three.
var untold = map[string]string{
	"Format":                    "how the version is written down",
	"Network":                   "every version has the same, or it is refused (network.Verify)",
	"Version":                   "the version's number, which is said with each change",
	"Prev":                      "the chain, which every kakel checks",
	"Epoch":                     "which data key is in use: it lets nobody in, and only goes up",
	"KeyCheck":                  "belongs to Epoch: a wrong one leaves records unread, and no one is let in",
	"Secrets.Epoch":             "which secrets key is in use: it lets nobody in, and only goes up",
	"Secrets.KeyCheck":          "belongs to Secrets.Epoch: with a wrong one nothing is opened or sealed, and no one is let in",
	"Secrets.Readers.Box":       "belongs to Secrets.Epoch: a wrong one opens nothing, and its computer says so as it asks again",
	"Secrets.Readers.Vault.Sig": "proves the key beside it, which is told: a wrong one lets nobody in",
	"Secrets.Recovery":          "belongs to Secrets.Epoch: what the sheet opens, which makes a new one each time it is used",
	"Secrets.RecoveryFor":       "which recovery sheet that is for, and a new sheet is told",
	"Secrets.Past":              "belongs to Secrets.Epoch: the keys before, sealed with the key",
	"Secrets.Due":               "says that a new secrets key is to be made: it lets nobody in",
	"DoorKey":                   "never changes once it is set (network.Verify), and the first one comes with the first hub, which is said",
}

// fullRoster has every field of a roster set, and every list one entry or
// more. Its laptop's admin key is pub.
func fullRoster(pub, loose ed25519.PublicKey) *network.Roster {
	key := func(b byte) []byte { return slices.Repeat([]byte{b}, 32) }
	dev := func(b byte, admin ed25519.PublicKey, role network.Role) network.Device {
		d := network.Device{Role: role, DeviceKey: key(b), HostKey: key(b + 1), BoxKey: key(b + 2), Admin: admin}
		d.ID = network.DeviceID(d.DeviceKey)
		return d
	}
	laptop, server := dev(10, pub, network.RoleAdmin), dev(20, nil, network.RoleServer)
	return &network.Roster{
		Format: 1, Network: "net", Version: 7, Prev: key(1), Devices: []network.Device{laptop, server},
		Admins: []ed25519.PublicKey{pub, loose}, RecoveryKey: key(2), RecoveryBoxKey: key(3), Epoch: 4, KeyCheck: key(4),
		Relays: []network.Relay{{Address: "hub-1", Pin: key(5), WireGuard: &network.RelayWG{Key: key(6), Port: 51820, Host: "wg.example"},
			Hub: &network.Hub{Device: server.ID, Port: 24000, Hosts: []string{"home.example"}, TCP: true, Moves: 1}}},
		Phones: []network.Phone{{ID: "phone-1", WireGuard: key(7), Addr: netip.MustParseAddr("10.98.99.50"),
			Kakel: &network.PhoneKakel{All: true, Devices: []string{laptop.ID},
				Keys: []network.PhoneBrowser{{Hub: netip.MustParseAddr("10.98.100.1"), Key: key(40), Browser: "Firefox", At: 1}},
				PIN:  &network.PhonePIN{Hash: key(41), Salt: key(42)[:16], Time: 2, Memory: 19 << 10}}}},
		PhoneAddrs: []network.PhoneAddr{{Addr: netip.MustParseAddrPort("10.98.99.2:80"), Device: server.ID, Port: "Web", Name: "web", Via: [][]byte{key(6)}}},
		PhoneNames: true, DoorKey: key(8),
		KakelHubs: []network.KakelHub{{Hub: "hub-1", Addr: netip.MustParseAddr("10.98.100.1")}},
		Secrets: &network.Secrets{Epoch: 3, KeyCheck: key(9), Recovery: key(30), RecoveryFor: key(3), Past: key(31), Due: true,
			Readers: []network.SecretsReader{{Device: laptop.ID, Vault: network.VaultKey{Key: key(32), Sig: key(33)}, Box: key(34)}}},
	}
}

// eachField calls f for every field in v, with a setter that changes it to
// something else, and with the path that names it, as "Relays.Hub.Port". A
// list is also made shorter and longer.
func eachField(t *testing.T, v reflect.Value, path string, f func(path, how string, change func())) {
	t.Helper()
	put := func(how string, to reflect.Value) {
		was := reflect.New(v.Type()).Elem()
		was.Set(v)
		f(path, how, func() { v.Set(to) })
		v.Set(was)
	}
	switch x := v.Interface().(type) {
	case jsontext.Value:
		put("set", reflect.ValueOf(jsontext.Value(`{"new":1}`)))
		return
	case netip.Addr:
		put("changed", reflect.ValueOf(x.Next()))
		return
	case netip.AddrPort:
		put("changed", reflect.ValueOf(netip.AddrPortFrom(x.Addr().Next(), x.Port())))
		return
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if fd := v.Type().Field(i); fd.IsExported() {
				eachField(t, v.Field(i), strings.TrimPrefix(path+"."+fd.Name, "."), f)
			}
		}
	case reflect.Pointer:
		put("taken away", reflect.Zero(v.Type()))
		eachField(t, v.Elem(), path, f)
	case reflect.Slice:
		if v.Len() == 0 {
			// Seen on another entry of its list, or the test says so.
			f(path, "", nil)
			return
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b := slices.Clone(v.Bytes())
			b[0] ^= 0x55
			put("changed", reflect.ValueOf(b).Convert(v.Type()))
			return
		}
		put("shorter", v.Slice(0, v.Len()-1))
		for i := range v.Len() {
			eachField(t, v.Index(i), path, f)
		}
	case reflect.String:
		put("changed", reflect.ValueOf(v.String()+"x").Convert(v.Type()))
	case reflect.Bool:
		put("changed", reflect.ValueOf(!v.Bool()))
	case reflect.Int:
		put("changed", reflect.ValueOf(int(v.Int())+1))
	case reflect.Int64:
		put("changed", reflect.ValueOf(v.Int()+1).Convert(v.Type()))
	case reflect.Uint64:
		put("changed", reflect.ValueOf(v.Uint()+1))
	default:
		t.Fatalf("%s is a %s, which this test doesn't know: teach it", path, v.Type())
	}
}

// copied is r and all in it, on its own, with its hash.
func copied(t *testing.T, r *network.Roster) *network.Roster {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var out network.Roster
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

// Whatever a version changes in the roster is told, marks a row of the list
// the recovery sheet signs, and is said to be undone when the sheet puts it
// back. Or it is in untold, with a reason. A field added to the roster fails
// here until it is one or the other.
func TestEveryFieldOfTheRosterIsShownAndTold(t *testing.T) {
	h := newHubHome(t)
	pub, _, _ := ed25519.GenerateKey(nil)
	loose, _, _ := ed25519.GenerateKey(nil)
	was := fullRoster(pub, loose)
	seen := map[string]bool{}
	at := copied(t, was)
	eachField(t, reflect.ValueOf(at).Elem(), "", func(path, how string, change func()) {
		if change == nil {
			if !seen[path] {
				t.Errorf("fullRoster sets no %s first: set it, so that this test sees it", path)
			}
			return
		}
		seen[path] = true
		if untold[path] != "" {
			return
		}
		change()
		now := copied(t, at)
		check := func(what string, was, now *network.Roster) {
			got := news(was, now, was, pub, nil)
			told := slices.DeleteFunc(slices.Clone(got), func(n News) bool { return n.Follows })
			if len(told) == 0 {
				t.Errorf("%s, %s%s: nobody is told", path, how, what)
				return
			}
			undone := false
			for _, n := range told {
				_, gone := n.undone(was, map[string]bool{})
				undone = undone || gone || n.Kind == NewsSheet
			}
			if !undone {
				t.Errorf("%s, %s%s: nobody is told that the sheet undid it: %+v", path, how, what, told)
			}
			held := []network.SignedRoster{{}, {Signer: pub}}
			p := h.laptop.pastOf(held, []*network.Roster{was, now})
			if path == "Admins" && slices.ContainsFunc(told, func(n News) bool { return n.Kind == NewsAdminKeyOff }) {
				// A key of nobody that went: there is nothing to put back.
				return
			}
			if len(p.letIn)+len(p.changed)+len(p.off)+len(p.secrets) == 0 && !slices.ContainsFunc(told, func(n News) bool { return n.Kind == NewsSheet || n.Kind == NewsOther }) {
				t.Errorf("%s, %s%s: no row of the sheet's list is marked", path, how, what)
			}
		}
		check("", was, now)
		check(", the other way", now, was)
	})
	for path := range untold {
		if !seen[path] {
			t.Errorf("the roster has no field %s", path)
		}
	}
	if len(seen) < 30 {
		t.Errorf("only %d fields seen: %v", len(seen), fmt.Sprint(seen))
	}
}

// What this kakel doesn't know can't be shown, wherever it is in the roster:
// the recovery sheet's list names it, and the sheet leaves it out. An ordinary
// change keeps it, as a newer kakel may have written it.
func TestTheSheetLeavesOutEveryFieldItDoesNotKnow(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	loose, _, _ := ed25519.GenerateKey(nil)
	want, err := json.Marshal(fullRoster(pub, loose))
	if err != nil {
		t.Fatal(err)
	}
	at := fullRoster(pub, loose)
	seen := map[string]bool{}
	eachField(t, reflect.ValueOf(at).Elem(), "", func(path, how string, change func()) {
		if how != "set" {
			return
		}
		seen[path] = true
		change()
		now := copied(t, at)
		next := now.Next()
		if _, kept := next.WithoutUnknown(); !slices.Equal(kept, []string{"new"}) {
			t.Errorf("%s: an ordinary change has %q of it left", path, kept)
		}
		clean, names := now.WithoutUnknown()
		if !slices.Equal(names, []string{"new"}) {
			t.Errorf("%s: the list names %q", path, names)
		}
		if got, err := json.Marshal(clean); err != nil || string(got) != string(want) {
			t.Errorf("%s: the sheet signs\n%s\nnot\n%s", path, got, want)
		}
	})
	if len(seen) < 6 {
		t.Errorf("only %v can hold a field that a newer kakel wrote", seen)
	}
}
