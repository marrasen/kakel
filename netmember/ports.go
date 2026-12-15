package netmember

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/marrasen/kakel/network"
)

// Ports of your kakels. A kakel offers named ports to the others in one
// ports record of its own ("T3 Code" at 127.0.0.1:3773), which only it
// may write. Each other kakel turns one on by hand: it then listens on
// 127.0.0.1 at the same port, and carries each connection to the kakel
// offering it, over serve. Which ports open at start is kept by each
// kakel in its own network folder (ports.json), never taken from a
// record: a stolen server kakel can offer a port, but it can't open one
// on your laptop.

// Port is one port a kakel offers to the others.
type Port struct {
	// Name is what the port is called, as "T3 Code".
	Name string `json:"name"`
	// Addr is where it answers on the kakel offering it, as
	// 127.0.0.1:3773. It is empty for a SOCKS port.
	Addr string `json:"addr,omitempty"`
	// SOCKS says the port is a SOCKS proxy: it reaches anything the
	// kakel offering it reaches, its LAN too.
	SOCKS bool `json:"socks,omitempty"`
}

// PortsBody is a ports record's body: the ports a kakel offers.
type PortsBody struct {
	Ports []Port `json:"ports"`
	// Shut says Everything is off on that kakel, so nobody reaches the
	// ports now. A kakel from before this was said leaves it out.
	Shut bool `json:"shut,omitempty"`
}

// ForPhones reports whether a phone can be given an address for p: a
// SOCKS port reaches anything, and is no service of its own.
func (p Port) ForPhones() bool { return !p.SOCKS }

// SSH reports whether p is SSH: it answers at port 22. Its name says
// nothing, as a web page may be called SSH too.
func (p Port) SSH() bool { return p.answersAt(22) }

// HTTPS reports whether p answers at 443, where web servers speak HTTPS.
func (p Port) HTTPS() bool { return p.answersAt(443) }

func (p Port) answersAt(port int) bool { return p.Number() == port }

// Number is the port p answers at, or 0 for a SOCKS port and for one
// whose address can't be read.
func (p Port) Number() int {
	if p.SOCKS {
		return 0
	}
	n, err := portOf(p.Addr)
	if err != nil {
		return 0
	}
	return n
}

// Limits on what a kakel offers.
const (
	// MostPorts is the most ports one kakel offers.
	MostPorts = 32
	// mostPortName is the longest a port's name may be, in bytes.
	mostPortName = 64
	// SOCKSPort is where a SOCKS port listens on the kakel using it.
	SOCKSPort = 1080
)

// ErrNoSuchPort says a kakel offers no port by that name.
var ErrNoSuchPort = errors.New("that kakel offers no port by that name")

// ParseOffer reads a port as kakel -serve -offer-port takes it:
// "T3 Code=127.0.0.1:3773", or "LAN=socks" for a SOCKS port.
func ParseOffer(s string) (Port, error) {
	name, addr, ok := strings.Cut(s, "=")
	if !ok {
		return Port{}, fmt.Errorf("%q: give a name and where it answers, as 'T3 Code=127.0.0.1:3773', or 'LAN=socks' for a SOCKS port", s)
	}
	p := Port{Name: strings.TrimSpace(name), Addr: strings.TrimSpace(addr)}
	if strings.EqualFold(p.Addr, "socks") {
		p.Addr, p.SOCKS = "", true
	}
	if err := p.Check(); err != nil {
		return Port{}, err
	}
	return p, nil
}

// Check reports what is wrong with p, as a sentence a person reads.
func (p Port) Check() error {
	switch {
	case p.Name == "":
		return errors.New("give the port a name, as T3 Code")
	case len(p.Name) > mostPortName:
		return fmt.Errorf("the port's name %q is too long: %d bytes at most", p.Name, mostPortName)
	case strings.ContainsFunc(p.Name, unicode.IsControl):
		return fmt.Errorf("the port's name %q has a control character in it", p.Name)
	case p.SOCKS && p.Addr != "":
		return fmt.Errorf("the SOCKS port %q answers anywhere: give it no address", p.Name)
	case p.SOCKS:
		return nil
	}
	_, err := portOf(p.Addr)
	if err != nil {
		return fmt.Errorf("the port %q: %w", p.Name, err)
	}
	return nil
}

// portOf is the port number in addr, host:port, checked.
func portOf(addr string) (int, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return 0, fmt.Errorf("%q is not an address and a port, as 127.0.0.1:3773", addr)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("%q: a port is a number from 1 to 65535", addr)
	}
	return n, nil
}

// Local is where the port listens on a kakel using it: 127.0.0.1, at
// the port it answers at on the kakel offering it, so a program there
// links to localhost:3773 as it would on that kakel; 1080 for SOCKS.
func (p Port) Local() string {
	n := SOCKSPort
	if !p.SOCKS {
		n, _ = portOf(p.Addr)
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(n))
}

// Where says where the port goes, in words: its address, or "SOCKS".
func (p Port) Where() string {
	if p.SOCKS {
		return "SOCKS proxy"
	}
	return p.Addr
}

// CheckPorts checks a list of ports a kakel offers: each sound, no two
// of one name, and not too many.
func CheckPorts(ports []Port) error {
	if len(ports) > MostPorts {
		return fmt.Errorf("a kakel offers %d ports at most", MostPorts)
	}
	seen := map[string]bool{}
	for _, p := range ports {
		if err := p.Check(); err != nil {
			return err
		}
		if seen[strings.ToLower(p.Name)] {
			return fmt.Errorf("two ports are called %q: give each its own name", p.Name)
		}
		seen[strings.ToLower(p.Name)] = true
	}
	return nil
}

// portRecords opens the ports records the local copy holds, not deleted,
// and passes each to each.
func (m *Member) portRecords(each func(rec network.Record, b PortsBody)) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return err
	}
	recs, err := m.Store.Records()
	if err != nil {
		return err
	}
	for _, s := range recs {
		if s.Kind != network.KindPort {
			continue
		}
		rec, err := network.OpenRecord(r, ring, nil, s)
		if err != nil {
			continue
		}
		var b PortsBody
		if !rec.Deleted && json.Unmarshal(rec.Body, &b) != nil {
			continue
		}
		each(rec, b)
	}
	return nil
}

// OwnPorts are the ports this kakel offers, as its own ports record in
// the local copy says.
func (m *Member) OwnPorts() ([]Port, error) {
	b, err := m.ownPorts()
	return b.Ports, err
}

// ownPorts is the body of this kakel's own ports record, empty for none.
func (m *Member) ownPorts() (PortsBody, error) {
	var out PortsBody
	err := m.portRecords(func(rec network.Record, b PortsBody) {
		if rec.Owner == m.Info.Device && !rec.Deleted {
			out = b
		}
	})
	return out, err
}

// ownPortsRecord is the ID of this kakel's ports record, "" for none.
func (m *Member) ownPortsRecord() (id string, deleted bool, err error) {
	err = m.portRecords(func(rec network.Record, _ PortsBody) {
		if rec.Owner == m.Info.Device {
			id, deleted = rec.ID, rec.Deleted
		}
	})
	return id, deleted, err
}

// OfferPorts makes ports the ports this kakel offers: its ports record
// is written, or marked deleted for none, when it says something else
// now. shut says Everything is off here, for the others to know why a
// port doesn't answer. It reports whether it wrote. The edit waits in the
// outbox for the next sync.
func (m *Member) OfferPorts(ports []Port, shut bool) (bool, error) {
	if err := CheckPorts(ports); err != nil {
		return false, err
	}
	now, err := m.ownPorts()
	if err != nil {
		return false, err
	}
	if slices.Equal(now.Ports, ports) && now.Shut == shut || len(now.Ports) == 0 && len(ports) == 0 {
		return false, nil
	}
	id, deleted, err := m.ownPortsRecord()
	if err != nil {
		return false, err
	}
	if id == "" {
		if len(ports) == 0 {
			return false, nil
		}
		id = network.NewOwnID(m.Info.Device)
	}
	if len(ports) == 0 {
		if deleted {
			return false, nil
		}
		_, err = m.Write(id, network.KindPort, m.Info.Device, nil, true)
		return err == nil, err
	}
	body, err := json.Marshal(PortsBody{Ports: ports, Shut: shut})
	if err != nil {
		return false, err
	}
	_, err = m.Write(id, network.KindPort, m.Info.Device, body, false)
	return err == nil, err
}

// Offered are the ports the other kakels of the roster offer, by device
// ID, as their ports records in the local copy say. A record whose owner
// left the roster offers nothing.
func (m *Member) Offered() map[string][]Port {
	out, _ := m.OfferedNow()
	return out
}

// OfferedNow is Offered, and the kakels among them that say Everything
// is off there.
func (m *Member) OfferedNow() (map[string][]Port, map[string]bool) {
	out, shut := map[string][]Port{}, map[string]bool{}
	r, err := m.Roster()
	if err != nil {
		return out, shut
	}
	_ = m.portRecords(func(rec network.Record, b PortsBody) {
		if rec.Deleted || rec.Owner == m.Info.Device || CheckPorts(b.Ports) != nil {
			return
		}
		if _, in := r.Device(rec.Owner); in && len(b.Ports) > 0 {
			out[rec.Owner] = b.Ports
			if b.Shut {
				shut[rec.Owner] = true
			}
		}
	})
	return out, shut
}

// portsFile keeps, in the network's folder, which ports of the other
// kakels are on here.
const portsFile = "ports.json"

// PortChoice is what the user chose here for a port another kakel
// offers: that it opens as this kakel starts. Whether it is on now is
// the program's, and not kept.
type PortChoice struct {
	// Kakel is the device ID of the kakel offering it, and Name the
	// port's.
	Kakel string `json:"kakel"`
	Name  string `json:"name"`
	// Local and SOCKS are what the user agreed to as they turned it on:
	// where it listens here, and whether it is a SOCKS proxy. It opens
	// by itself only while the kakel offering it still offers that.
	Local string `json:"local,omitempty"`
	SOCKS bool   `json:"socks,omitempty"`
	// AtStart says it opens as this kakel starts.
	AtStart bool `json:"atStart"`
	// UsePort says kakel -serve -use-port made the choice, not the user
	// in Settings: it lasts only while -use-port names the port. A choice
	// kept with no source, from before, was made in Settings.
	UsePort bool `json:"usePort,omitempty"`
}

// ChoiceFor is the choice that opens p, offered by the kakel with device
// ID kakel, at start, as the user agrees to it now.
func ChoiceFor(kakel string, p Port, atStart bool) PortChoice {
	return PortChoice{Kakel: kakel, Name: p.Name, Local: p.Local(), SOCKS: p.SOCKS, AtStart: atStart}
}

// Agreed reports whether p, as offered now, is what the user agreed to
// in c: it listens at the same place here, and is a SOCKS proxy only if
// it was one then. A choice kept before these were kept agreed to
// nothing.
func (c PortChoice) Agreed(p Port) bool {
	return c.Local != "" && c.Local == p.Local() && c.SOCKS == p.SOCKS
}

// PortChoices are the choices kept in the network's folder. A file that
// can't be read gives none, and is logged: no port opens at start, and
// the Window Log says why.
func (m *Member) PortChoices() []PortChoice {
	var out []PortChoice
	path := filepath.Join(m.Dir, portsFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		log.Printf("network: %s can't be read, so no port of your kakels opens at start: %v", path, err)
		return nil
	}
	return out
}

// SetPortChoice keeps c in place of the choice for its port, or drops it
// when it doesn't open at start.
func (m *Member) SetPortChoice(c PortChoice) error {
	all := slices.DeleteFunc(m.PortChoices(), func(o PortChoice) bool { return o.Kakel == c.Kakel && o.Name == c.Name })
	if c.AtStart {
		all = append(all, c)
	}
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(m.Dir, portsFile), raw)
}
