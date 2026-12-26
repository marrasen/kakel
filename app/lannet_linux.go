package app

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// lanDirect says kakel listens for your kakels on a home LAN on this
// system.
const lanDirect = true

// lanGateway names the network the interface ifName is on beyond its
// prefix: its default gateway, by address and hardware address, as
// /proc/net/route and /proc/net/arp say. ok says both were found: only
// then is the network told apart from others with the same prefix.
func lanGateway(ifName string, _ int) (id string, ok bool) {
	gw := ""
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", false
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// Iface Destination Gateway Flags …, in hex, little-endian.
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 || fs[0] != ifName || fs[1] != "00000000" {
			continue
		}
		// RTF_GATEWAY: the route goes through a gateway, not straight
		// out, as a VPN's point-to-point default route does.
		if flags, err := strconv.ParseUint(fs[3], 16, 32); err != nil || flags&0x2 == 0 {
			continue
		}
		raw, err := hex.DecodeString(fs[2])
		if err != nil || len(raw) != 4 {
			continue
		}
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], binary.BigEndian.Uint32(raw))
		gw = netip.AddrFrom4(b).String()
		break
	}
	_ = f.Close()
	if gw == "" || gw == "0.0.0.0" {
		return "", false
	}
	hw := arpHardware(gw, ifName)
	if hw == "" {
		// No hardware address known for the gateway: the network can't
		// be told apart, so it is never home.
		return gw, false
	}
	return gw + " " + hw, true
}

// arpHardware is the hardware address of ip on the interface ifName, as
// /proc/net/arp says, "" when it says none.
func arpHardware(ip, ifName string) string {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// IP address, HW type, Flags, HW address, Mask, Device.
		fs := strings.Fields(sc.Text())
		if len(fs) >= 6 && fs[0] == ip && fs[5] == ifName && fs[3] != "00:00:00:00:00:00" {
			return fs[3]
		}
	}
	return ""
}
