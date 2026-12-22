package network

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testSheet(t *testing.T) Sheet {
	t.Helper()
	code, err := NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	return Sheet{Code: code, SheetFacts: SheetFacts{Name: "Home: our house", Hosts: []string{"home.example.net", "203.0.113.7", "2001:db8::7"},
		Port: 51820, Door: []byte{0, 255, 3, 4, 5, 6, 7, 8, 9, 10}}}
}

func TestDoorKeyLetters(t *testing.T) {
	key := testSheet(t).Door
	s := DoorKeyLetters(key)
	if len(s) != 19 || strings.Count(s, "-") != 3 {
		t.Fatalf("a door key is written %q", s)
	}
	for _, as := range []string{s, strings.ToLower(s), strings.ReplaceAll(s, "-", " "), strings.ReplaceAll(s, "-", ""),
		strings.NewReplacer("O", "0", "I", "1", "B", "8").Replace(s), base64.StdEncoding.EncodeToString(key), " " + s + "\n"} {
		if got, err := ParseDoorKey(as); err != nil || !bytes.Equal(got, key) {
			t.Errorf("read %q: %x, %v", as, got, err)
		}
	}
	for _, as := range []string{"", s[:18], s + "A", "not a door key", strings.Replace(s, s[:1], "9", 1)} {
		if _, err := ParseDoorKey(as); !errors.Is(err, ErrBadDoorKey) {
			t.Errorf("read %q: %v", as, err)
		}
	}
}

// TestSheetIsReadBack: whole, on one line, retyped in small letters, and from
// a mail with other text around it.
func TestSheetIsReadBack(t *testing.T) {
	sheet := testSheet(t)
	text := sheet.Text()
	for name, as := range map[string]string{
		"whole":       text,
		"one line":    strings.Join(strings.Fields(text), " "),
		"windows":     strings.ReplaceAll(text, "\n", "\r\n"),
		"quoted":      "Hello,\n> " + strings.ReplaceAll(text, "\n", "\n> ") + "\nBye: now",
		"wide spaces": strings.NewReplacer("port: ", "port :   ", "key: ", "key :  ").Replace(text),
	} {
		got, bad, err := ReadSheet(as)
		if err != nil || len(bad) > 0 {
			t.Errorf("%s: %v %v", name, bad, err)
			continue
		}
		if !reflect.DeepEqual(got, sheet) {
			t.Errorf("%s: read %+v, want %+v", name, got, sheet)
		}
	}
	lower := strings.ToLower(text)
	if got, _, err := ReadSheet(lower); err != nil || got.Code != sheet.Code || !bytes.Equal(got.Door, sheet.Door) {
		t.Errorf("in small letters: %+v, %v", got, err)
	}
	got, bad, err := ReadSheet(sheet.Code.String())
	if err != nil || len(bad) > 0 || !reflect.DeepEqual(got, Sheet{Code: sheet.Code}) {
		t.Errorf("the code alone: %+v %v %v", got, bad, err)
	}
}

func TestSheetOfAPlainRelay(t *testing.T) {
	sheet := testSheet(t)
	sheet.SheetFacts = SheetFacts{Name: "Home", Relay: "relay.example.net:8443", Print: "SHA256:abc+/def"}
	got, bad, err := ReadSheet(strings.Join(strings.Fields(sheet.Text()), " "))
	if err != nil || len(bad) > 0 || !reflect.DeepEqual(got, sheet) {
		t.Fatalf("%+v %v %v", got, bad, err)
	}
}

// TestOldSheetIsRead: as beta.32 wrote it.
func TestOldSheetIsRead(t *testing.T) {
	code := testSheet(t).Code
	got, bad, err := ReadSheet("Recovery sheet for Home\nYour home: home.example.net, UDP port 51820\nRecovery code: " + code.String() + "\nKeep it on paper, away from your computers.\n")
	if err != nil || len(bad) > 0 || got.Code != code || got.Port != 51820 || !reflect.DeepEqual(got.Hosts, []string{"home.example.net"}) {
		t.Fatalf("%+v %v %v", got, bad, err)
	}
	got, bad, err = ReadSheet("Your home: no public name, UDP port 51820\nRecovery code: " + code.String())
	if err != nil || len(bad) > 0 || got.Port != 51820 || len(got.Hosts) != 0 {
		t.Fatalf("%+v %v %v", got, bad, err)
	}
}

func TestWornSheet(t *testing.T) {
	sheet := testSheet(t)
	text := sheet.Text()
	if _, _, err := ReadSheet(strings.Replace(text, sheet.Code.String()[:4], "????", 1)); !errors.Is(err, ErrBadCode) {
		t.Errorf("a code with letters missing: %v", err)
	}
	worn := strings.Replace(text, DoorKeyLetters(sheet.Door)[:4], "??", 1)
	worn = strings.Replace(worn, "51820", "5l82O", 1)
	worn = strings.Replace(worn, "home.example.net, 203.0.113.7, 2001:db8::7", "h ?", 1)
	got, bad, err := ReadSheet(worn)
	if err != nil || got.Code != sheet.Code || len(got.Hosts) > 0 || got.Door != nil || got.Port != 0 ||
		!reflect.DeepEqual(bad, []string{"Hub address", "UDP port", "Door key"}) {
		t.Errorf("%+v %v %v", got, bad, err)
	}
}

// A network may be called whatever its user likes, as the labels of the sheet:
// the sheet is read back all the same, also with its lines joined.
func TestANameLikeALabelIsReadBack(t *testing.T) {
	hub, plain := testSheet(t), testSheet(t)
	plain.SheetFacts = SheetFacts{Relay: "relay.example.net:443", Print: "SHA256:" + strings.Repeat("Q", 43)}
	for _, name := range []string{"Door key: x", "Door key: red", "UDP port: 5", "Hub address: h.example, UDP port: 5", "Recovery code: none",
		"Relay: a", "Hub over TCP: a", "Hub fingerprint: b", "Network: Home", "Your home: a.b, UDP port 5", "Code: 1 Door key: 2"} {
		for kind, sheet := range map[string]Sheet{"hub": hub, "relay": plain} {
			sheet.Name = name
			got, bad, err := ReadSheet(sheet.Text())
			if err != nil || len(bad) > 0 || !reflect.DeepEqual(got, sheet) {
				t.Errorf("%s, %q: %+v %v %v", kind, name, got, bad, err)
			}
			got, _, err = ReadSheet(strings.Join(strings.Fields(sheet.Text()), " "))
			if err != nil || got.Code != sheet.Code || got.Port != sheet.Port || !bytes.Equal(got.Door, sheet.Door) || !reflect.DeepEqual(got.Hosts, sheet.Hosts) {
				t.Errorf("%s, %q, in one line: %+v %v", kind, name, got, err)
			}
		}
	}
}

// The sheet promises only what is true: without a hub the computers that are
// left look for no new one.
func TestTheSheetOfARelayPromisesNoComputerThatIsLeft(t *testing.T) {
	hub := testSheet(t)
	relay := hub
	relay.Hosts, relay.Port, relay.Door = nil, 0, nil
	if s := hub.Text(); !strings.Contains(s, "as long as one other computer of the network, or a backup file, is left.") {
		t.Errorf("with a hub: %s", s)
	}
	if s := relay.Text(); strings.Contains(s, "other computer") || !strings.Contains(s, "as long as your hub still runs, or a backup file is left.") {
		t.Errorf("with only a hub: %s", s)
	}
}

// A sheet from an older kakel called its hub over TCP a relay: it is read as
// one of today.
func TestAnOlderSheetsRelayIsReadAsItsHub(t *testing.T) {
	sheet := testSheet(t)
	sheet.SheetFacts = SheetFacts{Name: "Home", Relay: "home.example.net:7443", Print: "SHA256:" + strings.Repeat("Q", 43)}
	now := sheet.Text()
	old := strings.NewReplacer("Hub over TCP:", "Relay:", "Hub fingerprint:", "Relay fingerprint:").Replace(now)
	if old == now {
		t.Fatalf("the sheet names no hub over TCP:\n%s", now)
	}
	for _, text := range []string{now, old} {
		got, bad, err := ReadSheet(text)
		if err != nil || len(bad) > 0 || got.Relay != sheet.Relay || got.Print != sheet.Print || got.Name != "Home" {
			t.Errorf("%+v %v %v from:\n%s", got.SheetFacts, bad, err, text)
		}
	}
}

// FuzzReadSheet reads whatever somebody typed, and what it makes of that once
// more.
func FuzzReadSheet(f *testing.F) {
	n := newNet(f)
	s := Sheet{SheetFacts: SheetFacts{Name: "Home", Hosts: []string{"home.example.net"}, Port: 24873, Door: make([]byte, DoorKeySize)}, Code: n.code}
	f.Add(s.Text())
	f.Add("Network: Home\nHub address: home.example.net\nUDP port: 1\nDoor key: AAAA-BBBB-CCCC-DDDD\nRecovery code: A")
	f.Add("Relay: h:1\nRelay fingerprint: x\nCode: " + n.code.String())
	f.Add("Hub over TCP: h:1\nHub fingerprint: x\nCode: " + n.code.String())
	f.Add("Your home: a.b, UDP port 5\nRecovery code: " + n.code.String())
	f.Fuzz(func(t *testing.T, text string) {
		if s, _, err := ReadSheet(text); err == nil {
			_, _, _ = ReadSheet(s.Text())
		}
	})
}

func TestSheetDiffers(t *testing.T) {
	a := testSheet(t).SheetFacts
	if d := a.Differs(a); d != nil {
		t.Fatal(d)
	}
	b := a
	b.Name, b.Hosts, b.Port, b.Door = "Cabin", []string{"x.example.net"}, 1, nil
	if d := a.Differs(b); !reflect.DeepEqual(d, []SheetFact{SheetName, SheetAddress, SheetPort, SheetDoor}) {
		t.Fatal(d)
	}
}

// copyOf is a copy as a kakel makes it.
func copyOf(t testing.TB, n *nw, more ...SignedRoster) Copy {
	t.Helper()
	sig, err := n.code.Vouch(n.r1)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := WrapDataKey(n.r1, n.key, n.r1.RecoveryBoxKey)
	if err != nil {
		t.Fatal(err)
	}
	return Copy{Rosters: append([]SignedRoster{n.v1}, more...), Vouch: RecoveryVouch{Version: n.r1.Version, Sig: sig},
		Keys: map[uint64][]byte{n.r1.Epoch: wrapped}}
}

func TestCopyOpens(t *testing.T) {
	n, other := newNet(t), newNet(t)
	v2, _ := next(t, n.r1, n.adminA, nil)
	c := copyOf(t, n, v2)
	r, from, err := c.Open(n.code)
	if err != nil || r.Version != 2 || len(from) != 2 {
		t.Fatalf("%+v %d %v", r, len(from), err)
	}
	if _, _, err := c.Open(other.code); !errors.Is(err, ErrNotThisCode) {
		t.Errorf("with another network's code: %v", err)
	}
	forged := c
	forged.Rosters = []SignedRoster{n.v1, other.v1}
	if _, _, err := forged.Open(n.code); err == nil {
		t.Error("a version that doesn't follow is taken")
	}
	fresh, _ := NewRecoveryCode()
	v3, err := signNext(n.r1, n.code.AdminKey(), func(r *Roster) {
		r.RecoveryKey, r.RecoveryBoxKey = pubOf(fresh.AdminKey()), fresh.BoxKey().PublicKey().Bytes()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := copyOf(t, n, v3).Open(n.code); !errors.Is(err, ErrCodeReplaced) {
		t.Errorf("a copy with a newer code: %v", err)
	}
	if bytes.Equal(c.Sum(), copyOf(t, n).Sum()) || !bytes.Equal(c.Sum(), copyOf(t, n, v2).Sum()) {
		t.Error("the sum doesn't name what is in the copy")
	}
}

// TestBackupOpensWithTheCodeOnly, and gives nothing away without it.
func TestBackupOpensWithTheCodeOnly(t *testing.T) {
	n, other := newNet(t), newNet(t)
	made := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	b := Backup{Copy: copyOf(t, n), Name: "Home", Made: made}
	file, err := b.Seal(n.r1.RecoveryBoxKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenBackup(file, n.code)
	if err != nil || got.Name != "Home" || !got.Made.Equal(made) || !bytes.Equal(got.Sum(), b.Sum()) {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, secret := range [][]byte{[]byte("Home"), []byte(n.r1.Network), []byte(n.laptop.dev.ID), n.r1.RecoveryBoxKey, n.r1.RecoveryKey} {
		if bytes.Contains(file, secret) {
			t.Errorf("the file says %q to anybody", secret)
		}
	}
	if _, err := OpenBackup(file, other.code); !errors.Is(err, ErrNotThisCode) {
		t.Errorf("with another code: %v", err)
	}
	for name, bad := range map[string][]byte{"cut short": file[:len(file)-9], "empty": nil, "another file": []byte("kakel recovery sheet"),
		"changed": append(bytes.Clone(file[:len(file)-1]), file[len(file)-1]^1), "first line only": file[:40]} {
		if _, err := OpenBackup(bad, n.code); !errors.Is(err, ErrNoBackup) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := OpenBackup([]byte("kakel backup 2 abc\nx"), n.code); !errors.Is(err, ErrNewerBackup) {
		t.Errorf("a newer one: %v", err)
	}
}

// Only who holds the code can say that it was replaced.
func TestOnlyTheCodeSaysThatItWasReplaced(t *testing.T) {
	n, other := newNet(t), newNet(t)
	fresh, err := NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	rekey := func(r *Roster) {
		r.RecoveryKey, r.RecoveryBoxKey = pubOf(fresh.AdminKey()), fresh.BoxKey().PublicKey().Bytes()
	}
	byCode, err := signNext(n.r1, n.code.AdminKey(), rekey)
	if err != nil {
		t.Fatal(err)
	}
	if !n.code.Replaces(byCode) {
		t.Error("a version that the code signed, and that names another, is no proof")
	}
	sameCode, err := signNext(n.r1, n.code.AdminKey(), func(*Roster) {})
	if err != nil {
		t.Fatal(err)
	}
	byAdmin, err := signNext(n.r1, n.adminA, rekey)
	if err != nil {
		t.Fatal(err)
	}
	forged := byAdmin
	forged.Signer = byCode.Signer
	changed := byCode
	changed.Data = append(bytes.Clone(byCode.Data), ' ')
	for name, sr := range map[string]SignedRoster{"signed by the code, which it still names": sameCode, "signed by an admin key": byAdmin,
		"signed by an admin key as the code": forged, "changed since": changed, "of another network": other.v1, "empty": {}} {
		if n.code.Replaces(sr) {
			t.Errorf("a version %s is taken as proof", name)
		}
	}
}

// A copy of empty records takes a hundred times its size in memory: it is
// counted before it is read.
func TestACopyWithTooMuchInItIsntRead(t *testing.T) {
	n := newNet(t)
	plain := copyOf(t, n)
	b, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	var c Copy
	// The version, its key, and what the vouch says.
	if err := UnmarshalCopy(b, &c, 4); err != nil || !bytes.Equal(c.Sum(), plain.Sum()) {
		t.Fatalf("a copy with as much in it as it may have: %v", err)
	}
	if err := UnmarshalCopy(b, &c, 3); !errors.Is(err, ErrTooMany) {
		t.Errorf("one more than it may have: %v", err)
	}
	for _, s := range []string{"", "[]", "{", `{"records":[{}`, `{"records":[{}]}}`} {
		if err := UnmarshalCopy([]byte(s), &c, 10); !errors.Is(err, ErrMalformed) {
			t.Errorf("%q: %v", s, err)
		}
	}

	big := Backup{Copy: plain, Name: "Home"}
	big.Records = make([]Sealed, MostInBackup+1)
	file, err := big.Seal(n.r1.RecoveryBoxKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBackup(file, n.code); !errors.Is(err, ErrNoBackup) {
		t.Errorf("a backup file with more in it than any network has: %v", err)
	}
}

// FuzzCopyOpen opens whatever a kakel hands over as a copy.
func FuzzCopyOpen(f *testing.F) {
	n := newNet(f)
	v2, _ := next(f, n.r1, n.adminA, nil)
	b, _ := json.Marshal(copyOf(f, n, v2))
	f.Add(b)
	f.Add([]byte(`{"rosters":[{}],"vouch":{"version":1},"keys":{"1":""},"heads":[{}],"records":[{}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		var c Copy
		if UnmarshalCopy(b, &c, 1000) != nil {
			return
		}
		_, _, _ = c.Open(n.code)
		_ = c.Sum()
	})
}

// FuzzOpenBackup opens whatever file the user chose.
func FuzzOpenBackup(f *testing.F) {
	n := newNet(f)
	file, _ := Backup{Copy: copyOf(f, n), Name: "Home"}.Seal(n.r1.RecoveryBoxKey)
	f.Add(file)
	f.Add(file[:40])
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = OpenBackup(b, n.code)
		_ = BackupFits(b, n.code)
	})
}
