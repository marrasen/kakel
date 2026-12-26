package network

import (
	_ "embed"
	"encoding/binary"
	"strings"

	"golang.org/x/crypto/argon2"

	"github.com/marrasen/kakel/internal/unhurried"
)

// wordList has 2048 English words, each known by its first four letters: the
// list of BIP-39, which is under the MIT licence.
//
//go:embed words.txt
var wordList string

// What FourWords costs. It is part of what two kakels agree on, so it never
// changes: some 200 ms on a laptop, and 64 MiB.
const (
	wordsTime    = 4
	wordsMemory  = 64 << 10
	wordsThreads = 1
)

// FourWords names the parts, public things that two screens show, in four
// words for people to compare: 44 bits. It is slow on purpose, so nobody can
// try enough keys to find another one with the same words. purpose keeps words
// for one question from answering another.
func FourWords(purpose string, parts ...[]byte) string {
	var in []byte
	for _, p := range parts {
		in = append(binary.BigEndian.AppendUint32(in, uint32(len(p))), p...)
	}
	time, memory := uint32(wordsTime), uint32(wordsMemory)
	if unhurried.Off {
		time, memory = 1, 8
	}
	sum := argon2.IDKey(in, []byte("kakel-four-words-v1\x00"+purpose), time, memory, wordsThreads, 8)
	n := binary.BigEndian.Uint64(sum)
	all := strings.Fields(wordList)
	out := make([]string, 4)
	for i := range out {
		out[i] = all[n&2047]
		n >>= 11
	}
	return strings.Join(out, " ")
}
