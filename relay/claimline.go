//go:build !js

package relay

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/marrasen/kakel/network"
)

// ClaimLine is all a kakel needs to claim a network relay that runs a
// hub, in one line, so nothing is copied apart: where it answers at home
// over UDP and TCP, its public names, its fingerprint, its door key and
// its claim token. A relay with no network prints it at each start.
//
// It is written as
//
//	kakel-claim udp=192.168.1.5:51820 tcp=192.168.1.5:7443 host=home.example.net port=51820 fingerprint=SHA256:… door=… token=…
//
// A kakel at home reaches the relay over the LAN with it, before any port
// is forwarded. (The hub's own line, kakelhub1., which a hub run by
// kakel prints, is another, and comes later.)
type ClaimLine struct {
	// UDP and TCP are the relay's addresses at home, ip:port.
	UDP, TCP []string
	// Hosts are its public names or addresses, -network-host.
	Hosts []string
	// Port is the hub's UDP port.
	Port  int
	Pin   []byte
	Door  []byte
	Token string
}

// claimLineStart starts a claim line.
const claimLineStart = "kakel-claim"

// String writes the line.
func (l ClaimLine) String() string {
	var b strings.Builder
	b.WriteString(claimLineStart)
	if len(l.UDP) > 0 {
		b.WriteString(" udp=" + strings.Join(l.UDP, ","))
	}
	if len(l.TCP) > 0 {
		b.WriteString(" tcp=" + strings.Join(l.TCP, ","))
	}
	if len(l.Hosts) > 0 {
		b.WriteString(" host=" + strings.Join(l.Hosts, ","))
	}
	if l.Port > 0 {
		b.WriteString(" port=" + strconv.Itoa(l.Port))
	}
	b.WriteString(" fingerprint=" + Fingerprint(l.Pin))
	b.WriteString(" door=" + base64.StdEncoding.EncodeToString(l.Door))
	b.WriteString(" token=" + l.Token)
	return b.String()
}

// IsClaimLine reports whether s looks like a claim line, so a field it
// was pasted into takes it whole.
func IsClaimLine(s string) bool {
	return strings.HasPrefix(strings.TrimSpace(s), claimLineStart+" ")
}

// ParseClaimLine reads what ClaimLine.String wrote. The relay's own
// printout around it may come along: only the line is read.
func ParseClaimLine(s string) (ClaimLine, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, claimLineStart+" "); i >= 0 {
		s = s[i:]
	}
	s, _, _ = strings.Cut(s, "\n")
	fields := strings.Fields(s)
	if len(fields) == 0 || fields[0] != claimLineStart {
		return ClaimLine{}, errors.New("that is not the relay's claim line: it starts with kakel-claim")
	}
	var l ClaimLine
	addrs := func(v string) ([]string, error) {
		var out []string
		for a := range strings.SplitSeq(v, ",") {
			if _, _, err := net.SplitHostPort(a); err != nil {
				return nil, fmt.Errorf("%q in the claim line is not an address with a port", a)
			}
			out = append(out, a)
		}
		return out, nil
	}
	for _, f := range fields[1:] {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			return ClaimLine{}, fmt.Errorf("%q in the claim line is not name=value; copy the line whole", f)
		}
		var err error
		switch k {
		case "udp":
			l.UDP, err = addrs(v)
		case "tcp":
			l.TCP, err = addrs(v)
		case "host":
			for h := range strings.SplitSeq(v, ",") {
				if err = network.CheckHubHost(h); err != nil {
					break
				}
				l.Hosts = append(l.Hosts, h)
			}
		case "port":
			if l.Port, err = strconv.Atoi(v); err == nil && (l.Port < 1 || l.Port > 65535) {
				err = fmt.Errorf("%q in the claim line is no port", v)
			}
		case "fingerprint":
			l.Pin, err = ParseFingerprint(v)
		case "door":
			l.Door, err = ParseDoorKey(v)
		case "token":
			l.Token = v
		}
		// Anything else is from a newer kakel, and passed by.
		if err != nil {
			return ClaimLine{}, err
		}
	}
	// A relay of this branch's first days wrote every LAN address it had,
	// as many as a computer with Docker's bridges has: the first ones are
	// kept, as many as an invite and the roster take.
	l.UDP = l.UDP[:min(len(l.UDP), network.MostInviteLAN)]
	l.TCP = l.TCP[:min(len(l.TCP), network.MostInviteLAN)]
	l.Hosts = l.Hosts[:min(len(l.Hosts), network.MostHubHosts)]
	switch {
	case len(l.Pin) == 0:
		return ClaimLine{}, errors.New("the claim line has no fingerprint: copy the line whole")
	case len(l.Door) == 0:
		return ClaimLine{}, errors.New("the claim line has no door key: copy the line whole")
	case l.Token == "":
		return ClaimLine{}, errors.New("the claim line has no claim token: copy the line whole")
	case len(l.UDP)+len(l.TCP)+len(l.Hosts) == 0:
		return ClaimLine{}, errors.New("the claim line has no address: start the relay with -network-host, or give its address")
	}
	return l, nil
}

// printClaimLine says the claim line, and what it is for.
func printClaimLine(out io.Writer, l ClaimLine) {
	_, _ = fmt.Fprintf(out, "kakel network relay: or paste this one line into kakel, Network › Make a network, at home:\n\n    %s\n\n", l)
}
