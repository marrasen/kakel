package app

import (
	"slices"
	"strings"
	"testing"
)

// -serve's own options are read with it, and refused without it.
func TestServeOptionsGoWithServe(t *testing.T) {
	o, err := ParseOptions([]string{"-serve", "-relay", "https://relay.example/k/secret", "-port", "2222", "-allow", "a.pub, b.pub"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Serves() || o.serve.relay != "https://relay.example/k/secret" || o.serve.port != 2222 || o.serve.allow != "a.pub, b.pub" {
		t.Errorf("read %+v", o.serve)
	}
	if o.OneOfMany() || o.Trays() || o.StartsInTray() {
		t.Error("kakel -serve hands over, shows in the tray, or starts in it")
	}
	for _, args := range [][]string{{"-relay", "x"}, {"-port", "22"}, {"-allow", "a.pub"}, {"-install"}} {
		if _, err := ParseOptions(args); err == nil || !strings.Contains(err.Error(), "goes with -serve") {
			t.Errorf("%q without -serve: %v", args, err)
		}
	}
	if _, err := ParseOptions([]string{"-serve", "-port", "70000"}); err == nil {
		t.Error("-port 70000 was taken")
	}
}

// ServeAsked finds -serve however it is written, before the options are read.
func TestServeAskedFindsServe(t *testing.T) {
	for args, want := range map[string]bool{
		"-serve":                      true,
		"--serve":                     true,
		"-serve=true":                 true,
		"-relay https://r/k/x -serve": true,
		"-serve=false":                false,
		"-serve=0":                    false,
		"-serve=1":                    true,
		"-serve=false -serve":         true,
		"-serve -serve=false":         false,
		"-tray":                       false,
		"-e sh -- -serve":             false,
		"":                            false,
	} {
		if got := ServeAsked(strings.Fields(args)); got != want {
			t.Errorf("ServeAsked(%q) = %v, want %v", args, got, want)
		}
	}
}

// The unit runs kakel -serve with the options given less -install, each a word of its own.
func TestTheServiceUnitRunsServe(t *testing.T) {
	unit := serviceUnit("/opt/kakel dir/kakel", []string{"-serve", "-install", "-relay", "https://r/k/a%b$c"})
	want := `ExecStart="/opt/kakel dir/kakel" "-serve" "-relay" "https://r/k/a%%b$$c"` + "\n"
	if !strings.Contains(unit, want) {
		t.Errorf("the unit has no line %q:\n%s", want, unit)
	}
	for _, line := range []string{"[Install]\nWantedBy=default.target", "Restart=on-failure", "KillMode=process"} {
		if !strings.Contains(unit, line) {
			t.Errorf("the unit has no %q:\n%s", line, unit)
		}
	}
}

// The unit leaves -allow out, with its value: the keys are let in once, as it is installed, and not again at every
// start.
func TestTheServiceUnitLeavesOutAllow(t *testing.T) {
	got := unitArgs([]string{"-serve", "-allow", "a.pub", "-relay", "x.pub", "--allow=c.pub", "-install", "-port", "0"})
	if want := []string{"-serve", "-relay", "x.pub", "-port", "0"}; !slices.Equal(got, want) {
		t.Errorf("the unit runs %q, want %q", got, want)
	}
}
