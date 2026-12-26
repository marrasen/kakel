package netmember

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
)

// Refusing a computer that asks to be let in to the synced secrets (#474). A
// question is only ever answered with a yes, GiveSecrets, by a computer that has
// the secrets: its user may also say no. The no is kept in this kakel's device
// record (DeviceBody.SecretsNo), by a name of the question alone, so the computer
// that asked can say who refused (SecretsRefused), and this one isn't asked the
// same question again. To ask again is a new question, with a new nonce, and so
// it is asked anew.

// mostRefused is how many refusals a device record keeps, the newest last.
const mostRefused = 16

// refusal names a, asked by the computer device in the network, in a refusal:
// a hash, so the record says nothing of the key.
func (a VaultAsk) refusal(networkID, device string) string {
	h := sha256.New()
	h.Write([]byte("kakel: a refused question to be let in to the synced secrets\x00" + networkID + "\x00" + device + "\x00"))
	h.Write(a.Vault.Key)
	h.Write(a.Nonce)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// RefuseSecrets is this computer's user's no to a, a question SecretsAsks
// listed: it isn't listed again, and the computer that asked hears of it at
// the next sync.
func (m *Member) RefuseSecrets(ctx context.Context, a SecretsAsk) error {
	if a.refusal == "" || slices.Contains(m.Told().SecretsNo, a.refusal) {
		return nil
	}
	m.Change(func(i *Info) {
		no := append(slices.Clone(i.SecretsNo), a.refusal)
		if len(no) > mostRefused {
			no = no[len(no)-mostRefused:]
		}
		i.SecretsNo = no
	})
	if err := m.writeDevice(); err != nil {
		return err
	}
	return m.SyncAll(ctx)
}

// SecretsRefused says which computer refused this one's question to be let in,
// by its device ID, while it asks: ok is false while none did. Only a computer
// that reads the secrets is asked, and so only its no counts: all one needs
// to write a refusal is in the asker's own record, which every kakel of the
// network reads.
func (m *Member) SecretsRefused() (device string, ok bool) {
	i := m.Told()
	if i.SecretsAsk == nil {
		return "", false
	}
	r, err := m.Roster()
	if err != nil {
		return "", false
	}
	no := i.SecretsAsk.refusal(i.Network, i.Device)
	for id, b := range m.devices() {
		if _, reads := r.Secrets.Reader(id); reads && slices.Contains(b.SecretsNo, no) {
			return id, true
		}
	}
	return "", false
}

// SecretsRefusedBy says which computer that reads the secrets refused the
// question named id (SecretsAsk.ID), by its device ID: ok is false while none
// did, as far as the records held say.
func (m *Member) SecretsRefusedBy(id string) (device string, ok bool) {
	r, err := m.Roster()
	if err != nil || id == "" {
		return "", false
	}
	for d, b := range m.devices() {
		if _, reads := r.Secrets.Reader(d); reads && slices.Contains(b.SecretsNo, id) {
			return d, true
		}
	}
	return "", false
}
