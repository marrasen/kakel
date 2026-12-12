package app

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"strings"
)

// lanGateway names the network the interface ifName is on beyond its
// prefix: its default gateway, by address and hardware address, as
// /proc/net/route and /proc/net/arp say. "" when it has none.
func lanGateway(ifName string, _ int) string {
	gw := ""
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// Iface Destination Gateway Flags …, in hex, little-endian.
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 || fs[0] != ifName || fs[1] != "00000000" {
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
	if gw == "" {
		return ""
	}
	return gw + " " + arpHardware(gw, ifName)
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
