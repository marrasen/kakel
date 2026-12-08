package settings

import (
	"os"
	"strings"
	"testing"
)

// Come back from another tab is kept apart from the share, at the top
// level, so a file with it on still loads in v0.12.2-beta.28. This build
// reads it back on the share; a share an older kakel removed takes its
// tick with it.
func TestBeta28ReadsAFileWithComeBackOn(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	on, err := s.AddShare("Pairing", "")
	if err != nil {
		t.Fatal(err)
	}
	off, err := s.AddShare("Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditShare(on.ID, func(sh *Share) { sh.Who.Links, sh.Who.Lasting = true, true }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"shareLasting"`) {
		t.Fatalf("come back is not kept apart:\n%s", raw)
	}
	beta28Shares(t, raw)
	if _, err := olderRead(raw); err != nil {
		t.Fatalf("an older build cannot read the file: %v", err)
	}

	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if sh, _ := again.Share(on.ID); !sh.Who.Lasting {
		t.Fatalf("read back, %q has come back off", sh.Name)
	}
	if sh, _ := again.Share(off.ID); sh.Who.Lasting {
		t.Fatalf("read back, %q has come back on", sh.Name)
	}
	if err := again.EditShare(on.ID, func(sh *Share) { sh.Who.Lasting = false }); err != nil {
		t.Fatal(err)
	}
	if raw, err = os.ReadFile(path); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"shareLasting"`) {
		t.Fatalf("turned off, come back is still kept:\n%s", raw)
	}
}
