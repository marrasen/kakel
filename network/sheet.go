package network

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The recovery sheet (review/network-from-nothing-plan.md, "Step 5, Your way
// back in"): what starting from nothing takes, on paper or in a file.

// ErrBadDoorKey says a door key was mistyped.
var ErrBadDoorKey = errors.New("that is not a door key; it has 16 letters in groups of four. Check it for typing mistakes")

// plainLetters takes out of s what doesn't matter in letters copied from
// paper: case, spaces and dashes, and the digits 0, 1 and 8, which kakel
// never writes, as they look like O, I and B.
func plainLetters(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '\t', '\n', '\r', '\u00a0', '\u2010', '\u2011', '\u2013', '\u2014':
			return -1
		case '0':
			return 'O'
		case '1':
			return 'I'
		case '8':
			return 'B'
		}
		return r
	}, strings.ToUpper(s))
}

// grouped writes letters in groups of four.
func grouped(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i:min(i+4, len(s))])
	}
	return b.String()
}

// DoorKeyLetters writes a door key as the recovery code is written: 16
// letters in groups of four.
func DoorKeyLetters(key []byte) string { return grouped(recoveryEncoding.EncodeToString(key)) }

// ParseDoorKey reads a door key as DoorKeyLetters writes it, or in base64, as
// kakel showed it before.
func ParseDoorKey(s string) ([]byte, error) {
	if l := plainLetters(s); len(l) == recoveryEncoding.EncodedLen(DoorKeySize) {
		if k, err := recoveryEncoding.DecodeString(l); err == nil {
			return k, nil
		}
	}
	if k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s)); err == nil && len(k) == DoorKeySize {
		return k, nil
	}
	return nil, ErrBadDoorKey
}

// SheetFacts are what the recovery sheet says beside the code: where the
// network's hub is. None is a secret that the code protects, but the door key
// lets anybody knock there.
type SheetFacts struct {
	// Name is what the network is called.
	Name string `json:"name"`
	// Hosts are the hub's public names or addresses, and Port its UDP port,
	// 0 for a network whose relays are no hubs.
	Hosts []string `json:"hosts,omitempty"`
	Port  int      `json:"port,omitzero"`
	// Door is the network's door key.
	Door []byte `json:"door,omitempty"`
	// Relay and Print are the address and fingerprint of a relay that is no
	// hub, for a network that has only such.
	Relay string `json:"relay,omitempty"`
	Print string `json:"print,omitempty"`
}

// Sheet is the recovery sheet.
type Sheet struct {
	SheetFacts
	Code RecoveryCode
}

// FactsOf is what the sheet of the network called name says: the first hub of
// r, as that is the one a new computer takes the place of.
func FactsOf(r *Roster, name string) SheetFacts {
	f := SheetFacts{Name: strings.Join(strings.Fields(name), " "), Door: slices.Clone(r.DoorKey)}
	if i := slices.IndexFunc(r.Relays, func(rl Relay) bool { return rl.Hub != nil }); i >= 0 {
		h := r.Relays[i].Hub
		f.Hosts, f.Port = slices.Clone(h.Hosts), h.Port
	} else if len(r.Relays) > 0 {
		f.Relay, f.Print = r.Relays[0].Address, "SHA256:"+base64.RawStdEncoding.EncodeToString(r.Relays[0].Pin)
	}
	return f
}

// SheetFact is one thing the sheet says.
type SheetFact int

// What a sheet says beside its code.
const (
	SheetName SheetFact = iota
	SheetAddress
	SheetPort
	SheetDoor
)

// Differs is what of f isn't so any more, as now says.
func (f SheetFacts) Differs(now SheetFacts) (out []SheetFact) {
	if f.Name != now.Name {
		out = append(out, SheetName)
	}
	if !slices.Equal(f.Hosts, now.Hosts) || f.Relay != now.Relay || f.Print != now.Print {
		out = append(out, SheetAddress)
	}
	if f.Port != now.Port {
		out = append(out, SheetPort)
	}
	if string(f.Door) != string(now.Door) {
		out = append(out, SheetDoor)
	}
	return out
}

// SheetRecord is the body of the network's one KindSheet record: what the
// newest sheet that its user said they have on paper says, so every laptop and
// desktop knows when it is old. The code isn't in it, only its public key.
type SheetRecord struct {
	SheetFacts
	Key ed25519.PublicKey `json:"key"`
	// Unknown holds fields that a newer kakel wrote.
	Unknown jsontext.Value `json:",embed"`
}

// SheetRecordID is the ID of that record: one ID every kakel of the network
// picks alike.
func SheetRecordID(networkID string) string {
	sum := sha256.Sum256([]byte("kakel recovery sheet\x00" + networkID))
	return hex.EncodeToString(sum[:16])
}

// SheetLine is one line of the sheet: what it is, and what it says.
type SheetLine struct{ Label, Text string }

// The sheet's labels. Read takes them in any case.
const (
	labelName  = "Network"
	labelHosts = "Hub address"
	labelPort  = "UDP port"
	labelDoor  = "Door key"
	labelRelay = "Hub over TCP"
	labelPrint = "Hub fingerprint"
	labelCode  = "Recovery code"
)

// NoHubAddress is what the sheet says of a hub with no public name.
const NoHubAddress = "none yet, only at home"

// Lines are the sheet's lines, the code last.
func (s Sheet) Lines() []SheetLine {
	out := []SheetLine{{labelName, s.Name}}
	if s.Port > 0 {
		at := NoHubAddress
		if len(s.Hosts) > 0 {
			at = strings.Join(s.Hosts, ", ")
		}
		out = append(out, SheetLine{labelHosts, at}, SheetLine{labelPort, strconv.Itoa(s.Port)})
	}
	if len(s.Door) > 0 {
		out = append(out, SheetLine{labelDoor, DoorKeyLetters(s.Door)})
	}
	if s.Relay != "" {
		out = append(out, SheetLine{labelRelay, s.Relay}, SheetLine{labelPrint, s.Print})
	}
	return append(out, SheetLine{labelCode, s.Code.String()})
}

// What the sheet is for, on it and beside it.
const (
	sheetOpensHub   = "This opens your network if every laptop and desktop is lost, as long as one other computer of the network, or a backup file, is left."
	sheetOpensRelay = "This opens your network if every laptop and desktop is lost, as long as your hub still runs, or a backup file is left."
	SheetKeep       = "Keep it on paper, away from your computers. Destroy the old sheet."
)

// Opens says what the sheet opens the network with. Where there is no hub, the
// computers that are left look for no new one (netmember.Member.AskNewHubs).
func (f SheetFacts) Opens() string {
	if f.Port == 0 || len(f.Door) == 0 {
		return sheetOpensRelay
	}
	return sheetOpensHub
}

// Text is the sheet as it is copied, saved and printed. ReadSheet reads it.
func (s Sheet) Text() string {
	var b strings.Builder
	b.WriteString("kakel recovery sheet\n\n")
	for _, l := range s.Lines() {
		fmt.Fprintf(&b, "%s: %s\n", l.Label, l.Text)
	}
	fmt.Fprintf(&b, "\n%s\n%s\n", s.Opens(), SheetKeep)
	return b.String()
}

// sheetLabels finds a label of the sheet, also one that an older kakel wrote.
// A longer one comes before one it ends with.
var sheetLabels = regexp.MustCompile(`(?i)\b(relay fingerprint|hub fingerprint|hub over tcp|hub address|recovery code|udp port|door key|your home|network|relay|code)[ \t]*:`)

// sheetLabel is the label at m in text, lower case, with a label of today
// read as the one an older kakel wrote for it: "hub over tcp" was "relay",
// and "hub fingerprint" was "relay fingerprint".
func sheetLabel(text string, m []int) string {
	switch l := strings.ToLower(text[m[2]:m[3]]); l {
	case "hub over tcp":
		return "relay"
	case "hub fingerprint":
		return "relay fingerprint"
	default:
		return l
	}
}

// ReadSheet reads the recovery sheet, whole and with whatever stands around
// it, or the code alone. Line ends don't matter, as a field of one line turns
// them to spaces. A sheet without a code that checks fails with ErrBadCode;
// what else can't be read is left out, and bad names its lines.
func ReadSheet(text string) (s Sheet, bad []string, err error) {
	if s.Code, err = FindRecoveryCode(text); err != nil {
		return s, nil, err
	}
	at := nameInSheet(text, sheetLabels.FindAllStringSubmatchIndex(text, -1))
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		v := text[m[1]:end]
		if nl := strings.IndexAny(v, "\r\n"); nl >= 0 {
			v = v[:nl]
		}
		v = strings.TrimSpace(v)
		switch sheetLabel(text, m) {
		case "network":
			s.Name = v
		case "hub address", "your home":
			s.Hosts = nil
			for w := range strings.FieldsFuncSeq(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
				if len(s.Hosts) < MostHubHosts && (strings.ContainsAny(w, ".:") || w == "localhost") && CheckHubHost(w) == nil {
					s.Hosts = append(s.Hosts, w)
				}
			}
			if len(s.Hosts) == 0 && v != "" && !strings.HasPrefix(v, NoHubAddress) && !strings.HasPrefix(v, "no public name") {
				bad = append(bad, labelHosts)
			}
			// An older sheet has the port on this line: "…, UDP port 51820".
			if _, p, ok := strings.Cut(v, "UDP port "); ok {
				s.Port = readPort(p)
			}
		case "udp port":
			if s.Port = readPort(v); s.Port == 0 {
				bad = append(bad, labelPort)
			}
		case "door key":
			words := strings.Fields(v)
			k, kerr := ParseDoorKey(v)
			for n := 1; kerr != nil && n <= min(4, len(words)); n++ {
				k, kerr = ParseDoorKey(strings.Join(words[:n], ""))
			}
			if s.Door = k; kerr != nil {
				bad = append(bad, labelDoor)
			}
		case "relay":
			if w := strings.Fields(v); len(w) > 0 {
				if _, _, err := net.SplitHostPort(w[0]); err == nil {
					s.Relay = w[0]
				} else {
					bad = append(bad, labelRelay)
				}
			}
		case "relay fingerprint":
			if w := strings.Fields(v); len(w) > 0 {
				s.Print = w[0]
			}
		}
	}
	return s, bad, nil
}

// nameInSheet takes the labels that are part of the network's name out of at,
// where the labels of the sheet text are: the name is the one line that says
// whatever its user likes, as "Door key: red". It ends with its line. In a text
// whose lines were joined, it ends at the last place where what stands under it
// on a sheet begins.
func nameInSheet(text string, at [][]int) [][]int {
	label := func(i int) string { return sheetLabel(text, at[i]) }
	name := 0
	for name < len(at) && label(name) != "network" {
		name++
	}
	if name == len(at) {
		return at
	}
	line := len(text)
	if nl := strings.IndexAny(text[at[name][1]:], "\r\n"); nl >= 0 {
		line = at[name][1] + nl
	}
	under, inside := name+1, map[string]bool{}
	for ; under < len(at) && at[under][0] < line; under++ {
		inside[label(under)] = true
	}
	if len(inside) == 0 {
		return at
	}
	cut := func(to int) [][]int { return slices.Concat(at[:name+1], at[to:]) }
	if under < len(at) {
		switch label(under) {
		case "udp port", "relay fingerprint":
			// Never right under the name.
		case "hub address", "your home", "relay":
			return cut(under)
		default:
			if !inside["hub address"] || !inside["udp port"] {
				return cut(under)
			}
		}
	}
	last := func(from int, is ...string) int {
		for i := len(at) - 1; i > from; i-- {
			if slices.Contains(is, label(i)) {
				return i
			}
		}
		return -1
	}
	// What stands right under it is one of these, and nothing after that says
	// another.
	begins := last(name, "your home")
	if i := last(name, "hub address"); i > 0 && last(i, "udp port") > 0 {
		begins = max(begins, i)
	}
	if i := last(name, "relay"); i > 0 && last(i, "relay fingerprint") > 0 {
		begins = max(begins, i)
	}
	if begins > 0 {
		return cut(begins)
	}
	for _, is := range [][]string{{"door key"}, {"relay"}, {"recovery code", "code"}} {
		if i := last(name, is...); i > 0 {
			return cut(i)
		}
	}
	return at
}

// readPort is the port v starts with, 0 for none.
func readPort(v string) int {
	w := strings.Fields(v)
	if len(w) == 0 {
		return 0
	}
	p, err := strconv.Atoi(strings.Trim(w[0], ".,"))
	if err != nil || p < 1 || p > 65535 {
		return 0
	}
	return p
}
