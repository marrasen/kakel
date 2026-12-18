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

// The unit leaves -network-join out, with its invite: the join starts as
// the unit is installed, and the spent invite isn't tried at every
// start. -offer-port, -use-port and -home stay.
func TestTheServiceUnitLeavesOutNetworkJoin(t *testing.T) {
	got := unitArgs([]string{"-serve", "-network-join", "kakel://network?x", "-install", "--network-join=kakel://network?y",
		"-offer-port", "T3 Code=127.0.0.1:3773", "-use-port", "nas/T3 Code", "-home"})
	if want := []string{"-serve", "-offer-port", "T3 Code=127.0.0.1:3773", "-use-port", "nas/T3 Code", "-home"}; !slices.Equal(got, want) {
		t.Errorf("the unit runs %q, want %q", got, want)
	}
}

// -use-port is given once for each port, as the kakel's name, a slash and
// the port's name, and goes with -serve, as -home does.
func TestUsePortGoesWithServe(t *testing.T) {
	o, err := ParseOptions([]string{"-serve", "-use-port", "nas/T3 Code", "-use-port", " desk / a/b ", "-home"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := o.serve.used(), []portUse{{"nas", "T3 Code"}, {"desk", "a/b"}}; !slices.Equal(got, want) || !o.serve.home {
		t.Fatalf("read %+v, home %v", got, o.serve.home)
	}
	for _, args := range [][]string{{"-use-port", "nas/T3 Code"}, {"-home"}} {
		if _, err := ParseOptions(args); err == nil || !strings.Contains(err.Error(), "goes with -serve") {
			t.Errorf("%q without -serve: %v", args, err)
		}
	}
	for _, bad := range []string{"T3 Code", "/T3 Code", "nas/", " / "} {
		if _, err := ParseOptions([]string{"-serve", "-use-port", bad}); err == nil {
			t.Errorf("-use-port %q was taken", bad)
		}
	}
}

// -offer-port is given once for each port, and checked as it is read;
// it goes with -serve, and two ports of one name are refused.
func TestOfferPortGoesWithServe(t *testing.T) {
	o, err := ParseOptions([]string{"-serve", "-offer-port", "T3 Code=127.0.0.1:3773", "-offer-port", "LAN=socks"})
	if err != nil {
		t.Fatal(err)
	}
	got := o.serve.ports()
	if len(got) != 2 || got[0].Name != "T3 Code" || got[0].Addr != "127.0.0.1:3773" || got[1].Name != "LAN" || !got[1].SOCKS {
		t.Fatalf("read %+v", got)
	}
	if _, err := ParseOptions([]string{"-offer-port", "T3 Code=127.0.0.1:3773"}); err == nil || !strings.Contains(err.Error(), "goes with -serve") {
		t.Errorf("-offer-port without -serve: %v", err)
	}
	for _, bad := range []string{"T3 Code", "T3 Code=127.0.0.1", "=127.0.0.1:3773"} {
		if _, err := ParseOptions([]string{"-serve", "-offer-port", bad}); err == nil {
			t.Errorf("-offer-port %q was taken", bad)
		}
	}
	if _, err := ParseOptions([]string{"-serve", "-offer-port", "a=127.0.0.1:1", "-offer-port", "A=127.0.0.1:2"}); err == nil {
		t.Error("two ports of one name were taken")
	}
}

// -hub runs the network's hub with kakel -serve, -hub-name and -hub-tcp
// go with it, and a port beside the name is refused. -hub with
// -network-join is refused: claiming the hub makes the kakel one of
// yours. -hub-claim stands alone.
func TestHubOptionsGoWithServe(t *testing.T) {
	o, err := ParseOptions([]string{"-serve", "-hub", "24873", "-hub-name", "home.example.net, 192.0.2.7", "-hub-tcp"})
	if err != nil {
		t.Fatal(err)
	}
	if o.serve.hub != 24873 || !o.serve.hubTCP || !slices.Equal(o.serve.hubHosts(), []string{"home.example.net", "192.0.2.7"}) {
		t.Errorf("read %+v", o.serve)
	}
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"-hub", "24873"}, "goes with -serve"},
		{[]string{"-serve", "-hub-name", "home.example.net"}, "goes with -hub"},
		{[]string{"-serve", "-hub-tcp"}, "goes with -hub"},
		{[]string{"-serve", "-hub", "70000"}, "-hub"},
		{[]string{"-serve", "-hub", "0"}, "0 is no port"},
		{[]string{"-serve", "-hub=0", "-install"}, "0 is no port"},
		{[]string{"-serve", "-hub", "24873", "-hub-name", "home.example.net:24873"}, "give the name alone"},
		{[]string{"-serve", "-hub", "24873", "-hub-name", "not a name"}, "-hub-name"},
		{[]string{"-serve", "-hub", "24873", "-network-join", "kakelnet2.x"}, "-network-join"},
	} {
		if _, err := ParseOptions(c.args); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: %v", c.args, err)
		}
	}
	if o, err := ParseOptions([]string{"-hub-claim"}); err != nil || !o.PrintsHubClaim() {
		t.Errorf("-hub-claim: %v", err)
	}
	// Told apart before the installer is thought of.
	if !HubClaimAsked([]string{"-hub-claim"}) || !HubClaimAsked([]string{"--hub-claim"}) || HubClaimAsked([]string{"-tray"}) || HubClaimAsked(nil) {
		t.Error("-hub-claim isn't told apart from the rest")
	}
}
