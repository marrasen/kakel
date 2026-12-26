//go:build !js

package relay

import (
	"encoding/base64"

	"github.com/marrasen/kakel/network"
)

// What one push of records may carry, for a kakel to stay inside: a relay
// refuses the whole push otherwise.
const (
	// MostPushed is how many records one push may carry, and
	// MostPushBytes how large it may be as it is sent.
	MostPushed    = mostPushed
	MostPushBytes = mostRecordPush
	// MostRecordBytes is how large a sealed record's box may be.
	MostRecordBytes = mostRecordBytes
)

// Size is how many bytes the record takes in a push as it is sent, or a
// few more: the relay counts the JSON, where the box is a third larger.
func (p PushedRecord) Size() int {
	const names = 256 // the field names, the signs around them and three numbers
	s := p.Sealed
	// JSON writes a letter as up to six.
	return names + 6*(len(s.ID)+len(s.Kind)+len(s.Sealer)) + inJSON(s.Nonce) + inJSON(s.Box) + inJSON(s.Sig)
}

// HeadSize is how many bytes a head takes in a push as it is sent, or a
// few more.
func HeadSize(sh network.SignedHead) int { return 64 + inJSON(sh.Data) + inJSON(sh.Sig) }

// inJSON is how long b is in JSON.
func inJSON(b []byte) int { return base64.StdEncoding.EncodedLen(len(b)) }
