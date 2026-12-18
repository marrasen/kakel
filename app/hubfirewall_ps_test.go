package app

import (
	"slices"
	"strings"
	"testing"
)

// The program's path goes to PowerShell as one single-quoted literal:
// backslashes as they are, every kind of single quote doubled, nothing
// expanded. A path holding a wildcard's characters is matched with -eq.
func TestFirewallScriptQuotesThePath(t *testing.T) {
	exe := `C:\Program Files\kakel's $HOME\kakel.exe`
	got := firewallScript(exe, "192.168.1.5")
	want := "$ErrorActionPreference = 'SilentlyContinue'\n" +
		"$c = @(Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -eq 'Internet' -or $_.IPv6Connectivity -eq 'Internet' } | " +
		"ForEach-Object { [string]$_.NetworkCategory })\n" +
		"$l = $null\n" +
		"$i = Get-NetIPAddress -IPAddress '192.168.1.5' | Select-Object -First 1\n" +
		"if ($i) { $p = Get-NetConnectionProfile -InterfaceIndex $i.InterfaceIndex | Select-Object -First 1; " +
		"if ($p) { $l = [pscustomobject]@{ Name = [string]$p.Name; Alias = [string]$p.InterfaceAlias; Category = [string]$p.NetworkCategory } } }\n" +
		`$r = @(Get-NetFirewallApplicationFilter -Program 'C:\Program Files\kakel''s $HOME\kakel.exe' | Get-NetFirewallRule | ` +
		"ForEach-Object { [pscustomobject]@{ Action = [string]$_.Action; Profile = [string]$_.Profile; " +
		"Enabled = [string]$_.Enabled; Direction = [string]$_.Direction } })\n" +
		"ConvertTo-Json -Compress -Depth 4 -InputObject ([pscustomobject]@{ Categories = $c; Lan = $l; Rules = $r })"
	if got != want {
		t.Fatalf("the script is\n%s\nnot\n%s", got, want)
	}
	if got := firewallScript(exe, ""); strings.Contains(got, "Get-NetIPAddress") || !strings.Contains(got, "Lan = $l") {
		t.Errorf("with no home address known, the script is\n%s", got)
	}
	for in, want := range map[string]string{
		`it's`:                     `'it''s'`,
		`C:\Users\O’Brien\k.exe`:   `'C:\Users\O’’Brien\k.exe'`,
		"a\u2018b\u201ac\u201bd'": "'a\u2018\u2018b\u201a\u201ac\u201b\u201bd'''",
	} {
		if q := psQuote(in); q != want {
			t.Errorf("psQuote(%s) = %s, not %s", in, q, want)
		}
	}
	brackets := `C:\Users\O’Brien\[kakel]\kakel.exe`
	if got := firewallScript(brackets, ""); !strings.Contains(got,
		`$r = @(Get-NetFirewallApplicationFilter | Where-Object { $_.Program -eq 'C:\Users\O’’Brien\[kakel]\kakel.exe' } | Get-NetFirewallRule | `) {
		t.Errorf("a path with [ ] is matched as\n%s", got)
	}
}

// What Windows says is read. Public is said only of the hub's own
// network, the one the router forwards to, and only when no rule lets
// kakel in on Public; only a Block that applies to that network, or to
// Private on a Public one, is a No given earlier.
func TestFirewallWordsFromWindows(t *testing.T) {
	// Allowed on Private alone: Windows writes an Allow for Private and
	// a Block for Public, each for TCP and for UDP.
	privateOnly := `"Rules":[` +
		`{"Action":"Allow","Profile":"Private","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Allow","Profile":"Private","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Block","Profile":"Public","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Block","Profile":"Public","Enabled":"True","Direction":"Inbound"}]`
	// Allowed on Private and Public.
	both := `"Rules":[{"Action":"Allow","Profile":"Private, Public","Enabled":"True","Direction":"Inbound"}]`
	homeWifi := func(cat string) string {
		return `"Lan":{"Name":"Home","Alias":"Wi-Fi","Category":"` + cat + `"}`
	}
	publicWifi := fwPublicWords(fwLan{Name: "Home", Alias: "Wi-Fi"})
	for _, c := range []struct {
		name, out string
		want      []string
	}{
		{"Private alone, on a Private network", `{"Categories":["Private"],` + homeWifi("Private") + `,` + privateOnly + `}`, nil},
		{"Private alone, on a Public network", `{"Categories":["Public"],` + homeWifi("Public") + `,` + privateOnly + `}`, []string{publicWifi}},
		{"allowed on Public, on a Public network", `{"Categories":["Public"],` + homeWifi("Public") + `,` + both + `}`, nil},
		{"an Allow for Public that is off", `{"Categories":["Public"],` + homeWifi("Public") + `,"Rules":[` +
			`{"Action":"Allow","Profile":"Any","Enabled":"False","Direction":"Inbound"}]}`, []string{publicWifi}},
		{"a VPN Public, the home's Wi-Fi Private", `{"Categories":["Public","Private"],` + homeWifi("Private") + `,` + privateOnly + `}`, nil},
		{"a Public network, the hub's connection not known", `{"Categories":["Public"],"Lan":null,` + privateOnly + `}`, nil},
		{"a Block for Any", `{"Categories":"Private","Rules":{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Inbound"}}`,
			[]string{fwBlockWords}},
		{"a Block for Any, on a Public network",
			`{"Categories":["Public"],` + homeWifi("Public") + `,"Rules":[{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Inbound"}]}`,
			[]string{publicWifi, fwBlockWords}},
		{"allowed on Public and a Block for Public, on a Public network",
			`{"Categories":["Public"],` + homeWifi("Public") + `,"Rules":[` +
				`{"Action":"Allow","Profile":"Public","Enabled":"True","Direction":"Inbound"},` +
				`{"Action":"Block","Profile":"Public","Enabled":"True","Direction":"Inbound"}]}`,
			[]string{fwBlockWords}},
		{"a Block for Domain and Private", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Domain, Private","Enabled":"True","Direction":"Inbound"}]}`,
			[]string{fwBlockWords}},
		{"a Block that is off", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Any","Enabled":"False","Direction":"Inbound"}]}`, nil},
		{"a Block going out", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Outbound"}]}`, nil},
		{"no rules, no network", `{"Categories":null,"Lan":null,"Rules":null}`, nil},
		{"wrapped in value", `{"Categories":{"value":["Private"],"Count":1},"Rules":{"value":[{"Action":"Block","Profile":"2","Enabled":"True","Direction":"Inbound"}],"Count":1}}`,
			[]string{fwBlockWords}},
	} {
		said, err := parseFirewall(c.out)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := firewallWords(said); !slices.Equal(got, c.want) {
			t.Errorf("%s: says %q", c.name, got)
		}
	}
	for _, bad := range []string{"", "Get-NetConnectionProfile : not found", `{"Categories":[1,`} {
		if _, err := parseFirewall(bad); err == nil {
			t.Errorf("%q is read", bad)
		}
	}
	if !strings.Contains(fwBlockWords, "tick kakel for Private networks") {
		t.Error("the block's words lost what to change")
	}
	for lan, want := range map[fwLan]string{
		{Name: "Home", Alias: "Wi-Fi"}: "Windows calls the network “Home” on Wi-Fi Public, and lets nothing in from it. If it is your home's, " +
			"open Settings › Network & internet › Wi-Fi, and set the network profile to Private.",
		{Alias: "Ethernet"}: "Windows calls the network on Ethernet Public, and lets nothing in from it. If it is your home's, " +
			"open Settings › Network & internet › Ethernet, and set the network profile to Private.",
	} {
		if got := fwPublicWords(lan); got != want {
			t.Errorf("Public on %+v says %q", lan, got)
		}
	}
}
