package netmember

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/marrasen/kakel/network"
)

// The version whose news were told is kept whole, with the names then, so
// what came after it can be told at the next start. A version that isn't
// held is not noted, and a broken file is an error, not news of everything.
func TestNewsToldIsKept(t *testing.T) {
	h := newHubHome(t)
	if r, names, err := h.laptop.NewsTold(); r != nil || names != nil || err != nil {
		t.Fatalf("before anything was told: %v, %v, %v", r, names, err)
	}
	start := roster(t, h.laptop)
	called := map[string]string{h.desktop.Info.Device: "robin-desktop"}
	if err := h.laptop.KeepNewsTold(start, called); err != nil {
		t.Fatal(err)
	}
	_, other := mustSign(t, start, h.admin, flip)
	if err := h.laptop.KeepNewsTold(other, nil); err != nil {
		t.Fatal(err)
	}
	goOn(t, h.laptop, func(cur *network.Roster) network.SignedRoster {
		sr, _ := mustSign(t, cur, h.admin2, func(r *network.Roster) { r.Phones = append(r.Phones, somePhone(9)) })
		return sr
	}, 1)
	was, names, err := h.laptop.NewsTold()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(was.Hash(), start.Hash()) || names[h.desktop.Info.Device] != "robin-desktop" {
		t.Fatalf("kept version %d with the names %v, not version %d", was.Version, names, start.Version)
	}
	if out := h.laptop.News(was, nil); len(out) != 1 {
		t.Fatalf("the news since are %+v, not the phone alone", out)
	}
	if err := os.WriteFile(filepath.Join(h.laptop.Dir, newsToldFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, _, err := h.laptop.NewsTold(); err == nil {
		t.Fatalf("a broken file gave version %v", r)
	}
}
