package secrets

import (
	"testing"
	"time"
)

// A join noted in the file goes after 30 days and 100 saves of the file. A
// kakel whose clock is a year ahead, saving the file, drops none at once; one
// whose clock is a year behind keeps them until enough saves came.
func TestAJoinNoteOutlivesAWrongClock(t *testing.T) {
	now := time.Now()
	j := joinNote{From: "a", To: "b", At: now.UnixMilli(), Saves: 7}
	if joinOld(j, 8, now.AddDate(1, 0, 0)) {
		t.Error("a clock a year ahead drops the note at the next save")
	}
	if joinOld(j, 7+joinsKeptSaves, now.Add(29*24*time.Hour)) {
		t.Error("dropped within 30 days")
	}
	if !joinOld(j, 7+joinsKeptSaves, now.Add(31*24*time.Hour)) {
		t.Error("kept after 30 days and 100 saves")
	}
	// A note from a kakel before notes counted saves goes by the same.
	if joinOld(joinNote{At: now.UnixMilli()}, 5, now.AddDate(1, 0, 0)) {
		t.Error("an older note is dropped at once by a clock ahead")
	}
}
