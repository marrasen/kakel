package network

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// Letting a computer in with four words. The joining kakel and the one that
// made the invite each make them of what they have themselves, and people
// compare the two screens. They are made of:
//
//   - all that the invite holds, as each read it: the network, the relays with
//     their certificates and addresses, the roster trusted first, the role, the
//     door key and the secret, and what a newer kakel put there. Not of how the
//     text was pasted, as mail breaks a long line;
//   - the enrolment as the joining kakel signed it: its device, host and box
//     keys, its own admin key, its name, and whatever else is put in it.
//
// So somebody who read the invite and sits in between, and swaps any of that,
// has the two screens show different words. To have them show the same, they
// must find keys of their own that give the very same 44 bits. They can't work
// ahead, as the invite's secret is new each time, and the words to hit hang on
// keys that the joining kakel makes only as it joins. That leaves them the
// invite's quarter of an hour, and each try costs a fifth of a second and 64 MiB
// (FourWords). Even a hundred thousand tries a second, all that time, hit once in
// some 195 000 joins.
//
// # With an older kakel
//
// One of v0.12.2-beta.32 or older knows no words. Both screens then show the
// device key's fingerprint. Each says what it knows: the invite, that its maker
// knows the words (Invite.Words), and the enrolment, that the joining kakel does
// (Enrolment.KnowsWords). Somebody in between can change the invite, but not what
// the joining kakel signed. So:
//
//   - Two that know the words, and the invite's word of them taken out on the way:
//     the joining one shows its fingerprint, and says to choose None of these if it
//     is asked about words. The other asks about words, as the enrolment is signed.
//     The two can't be taken for the same.
//   - The same, with the enrolment swapped for one of their own that says nothing
//     of the words: both screens show a fingerprint, and not the same one, as they
//     don't hold the joining kakel's key.
//   - An older one joins at one that knows the words, or the other way round: the
//     two compare the fingerprint, as before there were words. It is the joining
//     kakel's key alone, and covers nothing of the invite. So somebody who swaps
//     the invite for one with their own relay and roster, and passes the enrolment
//     on untouched, has both screens show the same fingerprint, and the joining
//     kakel takes their roster. Nothing here can tell: the older kakel neither shows
//     nor sends anything more. It ends once both are updated.
//
// # What the words don't stop
//
// They are compared where the invite was made, so they guard that network: nobody
// comes into it whose words weren't picked. They can't hold back somebody who swaps
// the invite whole for one to a network of their own, and lets the joining kakel in
// there at once. It has only their invite to go by. What shows it is that the
// computer that made the invite asks nothing, or still asks, while the joining one
// says that it is in. So that one says then to leave if nobody let it in.
//
// On a laptop or desktop that advice comes too late for what its user ticked: it
// shares its saved machines, and the use of itself, the moment it is let in, so the
// stranger's network has both before anybody can read it.

// joinWordsFor is FourWords' purpose for a join. It never changes.
const joinWordsFor = "let a kakel in to a network"

// JoinWords are the four words of a join with this invite, whose text is text:
// sealed is the enrolment, as Enrol made it. They are "" when the joining kakel
// doesn't know them, or the invite doesn't say that its maker does. It takes a
// fifth of a second, and more on a small computer.
func (i Invite) JoinWords(text string, sealed []byte) (string, error) {
	_, held, err := readInvite(text)
	if err != nil {
		return "", err
	}
	e, data, err := i.openSealed(sealed)
	if err != nil || !e.KnowsWords || !i.Words {
		return "", err
	}
	return FourWords(joinWordsFor, held, data), nil
}

// OtherWords are n sets of four words made at random, to show beside words for
// somebody to pick the right one. Every word in them is another one, so any of
// them tells the sets apart.
func OtherWords(words string, n int) ([]string, error) {
	all := strings.Fields(wordList)
	taken := map[string]bool{}
	for _, w := range strings.Fields(words) {
		taken[w] = true
	}
	out := make([]string, n)
	for i := range out {
		set := make([]string, 0, 4)
		for len(set) < cap(set) {
			at, err := rand.Int(rand.Reader, big.NewInt(int64(len(all))))
			if err != nil {
				return nil, err
			}
			if w := all[at.Int64()]; !taken[w] {
				taken[w] = true
				set = append(set, w)
			}
		}
		out[i] = strings.Join(set, " ")
	}
	return out, nil
}

// Shuffled is 0 to n-1 in an order nobody can tell ahead.
func Shuffled(n int) ([]int, error) {
	out := make([]int, n)
	for i := range out {
		at, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, err
		}
		j := int(at.Int64())
		out[i] = out[j]
		out[j] = i
	}
	return out, nil
}
