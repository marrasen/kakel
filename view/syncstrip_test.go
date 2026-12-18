package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
)

// The foot of the Machines pane says the network's sync state in words,
// slides up as the kakel is in a network, fades its words and its dot's
// colour from one state to the next, and slides back down as it leaves:
// nothing pops.
func TestTheSyncStripSaysTheStateAndFades(t *testing.T) {
	now := time.Now()
	win, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(now)
	st.Network.Sync, st.Network.SyncTone = "", ""
	publish(st)
	settle()
	foot := win.serversView.foot
	if v := foot.in.Value(); v > 0.01 {
		t.Fatalf("the strip shows %v with no sync state", v)
	}

	// In a network: it slides up.
	st.Network.Sync, st.Network.SyncTone = "Syncing…", "busy"
	publish(st)
	frames(3)
	if v := foot.in.Value(); v <= 0.01 || v >= 0.99 {
		t.Errorf("the strip is %v in a few frames after it came: it popped rather than slid", v)
	}
	settle()
	if v := foot.in.Value(); v < 0.99 || foot.words.Text != "Syncing…" {
		t.Fatalf("the strip settled at %v saying %q", v, foot.words.Text)
	}

	// Synced: the words and the dot fade over, frame by frame.
	st.Network.Sync, st.Network.SyncTone = "Synced", "synced"
	publish(st)
	var inks []float32
	for range 6 {
		frames(1)
		inks = append(inks, foot.inked.Value())
	}
	if foot.words.Text != "Synced" {
		t.Errorf("the strip says %q", foot.words.Text)
	}
	for i := 1; i < len(inks); i++ {
		if inks[i] < inks[i-1] {
			t.Errorf("the dot's fade went back, frame by frame: %v", inks)
		}
	}
	if inks[0] >= 0.99 || inks[len(inks)-1] <= inks[0] {
		t.Errorf("the dot did not fade over frames: %v", inks)
	}
	settle()

	// The relay away with edits waiting.
	st.Network.Sync, st.Network.SyncTone = "2 changes waiting: the relay can't be reached", "waiting"
	publish(st)
	settle()
	if foot.words.Text != st.Network.Sync || foot.tone != "waiting" {
		t.Errorf("the strip says %q in tone %q", foot.words.Text, foot.tone)
	}

	// Out of the network: it slides back down.
	st.Network.Sync, st.Network.SyncTone = "", ""
	publish(st)
	frames(3)
	if v := foot.in.Value(); v <= 0.01 || v >= 0.99 {
		t.Errorf("the strip is %v in a few frames after it went: it popped rather than slid", v)
	}
	settle()
	if v := foot.in.Value(); v > 0.01 {
		t.Errorf("the strip settled at %v once out of the network", v)
	}
}

// TestShotsSyncStrip writes the Machines pane's foot strip in each state
// and frames of it moving between them: run with KAKEL_SHOTS and DISPLAY
// set, as TestShots is.
func TestShotsSyncStrip(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "sync-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		shot(name)
	}
	now := time.Now()
	_, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	st := kakelsState(now)
	st.Network.Sync, st.Network.SyncTone = "", ""
	publish(st)
	settle()
	for _, s := range []struct{ name, words, tone string }{
		{"in", "Syncing…", "busy"},
		{"synced", "Synced", "synced"},
		{"waiting", "2 changes waiting: the relay can't be reached", "waiting"},
		{"sending", "Sending 2 changes…", "busy"},
		{"problem", "Refused an old copy the relay offered: see the Window Log", "problem"},
		{"aside", "The relay didn't take 2 changes: see the Window Log", "problem"},
		{"synced-again", "Synced", "synced"},
		{"out", "", ""},
	} {
		st.Network.Sync, st.Network.SyncTone = s.words, s.tone
		publish(st)
		moving(s.name)
	}
}
