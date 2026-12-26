package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
)

// How a kakel was reached before it joined (#360). Its device record
// carries the host key it served Everything with and a hash of its code
// on a public relay, so a kakel that saved it can move it to its card.
//
// Host keys are public: any kakel of the network could write another's
// old host key into its own record. So the record also carries that
// key's signature over the network, the device and the device's key
// (ServeProof), and a claim whose signature doesn't check is dropped. A
// stolen headless server can't pose as another kakel this way. A
// portable copy holds the host key it was made with, so it signs too:
// the code hash tells it and the installed kakel apart.
//
// Codes on a public relay are short. A quick hash of one would be undone
// by trying them all in minutes, giving each kakel of the network (and a
// removed one with an old copy) every other kakel's way in. So the hash
// is argon2id, salted with the network and the device, and takes about
// 50 ms: trying every code takes years.

// The argon2id settings of CodeHash: about 50 ms on a desktop.
const (
	codeHashTime    = 2
	codeHashMemory  = 32 * 1024 // KiB
	codeHashThreads = 1
	codeHashLen     = 16
)

// CodeHash is how the device record of device, in network, names its
// code on a public relay: hex of a 16-byte argon2id hash salted with
// both, "" for no code. It takes about 50 ms, so it is never run on the
// program's goroutine more than once for a code.
func CodeHash(network, device, code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	salt := []byte("kakel relay code v2\x00" + network + "\x00" + device)
	return hex.EncodeToString(argon2.IDKey([]byte(code), salt, codeHashTime, codeHashMemory, codeHashThreads, codeHashLen))
}

// serveMessage is what a kakel signs with its old host key to prove it
// holds it: kept apart from anything else that key signs, and tied to
// the network, the device and the device's own key.
func serveMessage(network, device string, deviceKey []byte) []byte {
	var b bytes.Buffer
	b.WriteString("kakel serve key v1\x00")
	b.WriteString(network)
	b.WriteByte(0)
	b.WriteString(device)
	b.WriteByte(0)
	b.Write(deviceKey)
	return b.Bytes()
}

// ServeProof is the signature host makes, proving the device of network
// with deviceKey holds it, as a device record carries it: base64 of the
// SSH signature.
func ServeProof(host ssh.Signer, network, device string, deviceKey []byte) (string, error) {
	sig, err := host.Sign(nil, serveMessage(network, device, deviceKey))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(ssh.Marshal(sig)), nil
}

// Served is how another kakel of the network was reached before it
// joined, as its device record says (DeviceBody).
type Served struct {
	ServeKey, ServeSig, CodeHash string
}

// ServeKeyOf is the host key s says device of network served with,
// when the roster r holds device and the signature proves the device
// holds that key; false otherwise.
func ServeKeyOf(r *network.Roster, networkID, device string, s Served) (ssh.PublicKey, bool) {
	if r == nil || s.ServeKey == "" || s.ServeSig == "" {
		return nil, false
	}
	d, ok := r.Device(device)
	if !ok {
		return nil, false
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.ServeKey))
	if err != nil {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(s.ServeSig)
	if err != nil {
		return nil, false
	}
	var sig ssh.Signature
	if ssh.Unmarshal(raw, &sig) != nil {
		return nil, false
	}
	if pk.Verify(serveMessage(networkID, device, d.DeviceKey), &sig) != nil {
		return nil, false
	}
	return pk, true
}

// SetServed keeps how this kakel was reached before it joined: host,
// the host key it served Everything with (nil for none), signed to
// prove it holds it, and a hash of code, its code on a public relay
// ("" for none). When they changed, it writes its device record with
// them and sends it to the relay. An edit the relay can't take now
// waits in the outbox. The hash takes about 50 ms: call it off the
// program's goroutine.
func (m *Member) SetServed(ctx context.Context, host ssh.Signer, code string) error {
	var key, sig string
	if host != nil {
		key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey())))
	}
	own := m.keys().Device.Public().(ed25519.PublicKey)
	hash := CodeHash(m.Info.Network, m.Info.Device, code)
	if key == m.Info.ServeKey && hash == m.Info.CodeHash && (key == "" || m.ownProofHolds(own)) {
		return nil
	}
	if host != nil {
		var err error
		if sig, err = ServeProof(host, m.Info.Network, m.Info.Device, own); err != nil {
			return err
		}
	}
	m.Change(func(i *Info) { i.ServeKey, i.ServeSig, i.CodeHash = key, sig, hash })
	if err := m.Save(); err != nil {
		return err
	}
	return m.PushName(ctx)
}

// ownProofHolds reports whether the signature this kakel keeps proves
// its host key for the device it is now, with own its device key: after
// its keys are replaced it has a new device ID and key, and the proof
// made for the old ones holds no longer.
func (m *Member) ownProofHolds(own ed25519.PublicKey) bool {
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.Info.ServeKey))
	if err != nil {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(m.Info.ServeSig)
	if err != nil {
		return false
	}
	var sig ssh.Signature
	if ssh.Unmarshal(raw, &sig) != nil {
		return false
	}
	return pk.Verify(serveMessage(m.Info.Network, m.Info.Device, own), &sig) == nil
}

// Served is how each other kakel of the network was reached before it
// joined, by device ID, as their device records in the local copy say.
// A host key whose signature doesn't prove the kakel holds it is
// dropped, and a kakel whose record then says nothing is left out.
func (m *Member) Served() map[string]Served {
	out := map[string]Served{}
	r, err := m.Roster()
	if err != nil {
		return out
	}
	for owner, b := range m.devices() {
		s := Served{ServeKey: strings.TrimSpace(b.ServeKey), ServeSig: b.ServeSig, CodeHash: b.CodeHash}
		if _, ok := ServeKeyOf(r, m.Info.Network, owner, s); !ok {
			s.ServeKey, s.ServeSig = "", ""
		}
		if s.ServeKey != "" || s.CodeHash != "" {
			out[owner] = s
		}
	}
	return out
}
