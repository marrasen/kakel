package app

import (
	"slices"
	"strings"
	"testing"
)

// The program's path goes to PowerShell as one single-quoted literal:
// backslashes as they are, a ' doubled, nothing expanded.
func TestFirewallScriptQuotesThePath(t *testing.T) {
	exe := `C:\Program Files\kakel's $HOME\kakel.exe`
	got := firewallScript(exe)
	want := "$ErrorActionPreference = 'SilentlyContinue'\n" +
		"$c = @(Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -eq 'Internet' -or $_.IPv6Connectivity -eq 'Internet' } | " +
		"ForEach-Object { [string]$_.NetworkCategory })\n" +
		`$r = @(Get-NetFirewallApplicationFilter -Program 'C:\Program Files\kakel''s $HOME\kakel.exe' | Get-NetFirewallRule | ` +
		"ForEach-Object { [pscustomobject]@{ Action = [string]$_.Action; Profile = [string]$_.Profile; " +
		"Enabled = [string]$_.Enabled; Direction = [string]$_.Direction } })\n" +
		"ConvertTo-Json -Compress -Depth 4 -InputObject ([pscustomobject]@{ Categories = $c; Rules = $r })"
	if got != want {
		t.Fatalf("the script is\n%s\nnot\n%s", got, want)
	}
	if q := psQuote(`it's`); q != `'it''s'` {
		t.Errorf("psQuote: %s", q)
	}
}

// What Windows says is read, and only a Block that applies to the
// network now, or to Private on a Public one, is a No given earlier.
func TestFirewallWordsFromWindows(t *testing.T) {
	// Allowed on Private alone: Windows writes an Allow for Private and
	// a Block for Public, each for TCP and for UDP.
	privateOnly := `"Rules":[` +
		`{"Action":"Allow","Profile":"Private","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Allow","Profile":"Private","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Block","Profile":"Public","Enabled":"True","Direction":"Inbound"},` +
		`{"Action":"Block","Profile":"Public","Enabled":"True","Direction":"Inbound"}]`
	for _, c := range []struct {
		name, out string
		want      []string
	}{
		{"Private alone, on a Private network", `{"Categories":["Private"],` + privateOnly + `}`, nil},
		{"Private alone, on a Public network", `{"Categories":["Public"],` + privateOnly + `}`, []string{fwPublicWords}},
		{"a Block for Any", `{"Categories":"Private","Rules":{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Inbound"}}`,
			[]string{fwBlockWords}},
		{"a Block for Any, on a Public network",
			`{"Categories":["Public"],"Rules":[{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Inbound"}]}`,
			[]string{fwPublicWords, fwBlockWords}},
		{"a Block for Domain and Private", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Domain, Private","Enabled":"True","Direction":"Inbound"}]}`,
			[]string{fwBlockWords}},
		{"a Block that is off", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Any","Enabled":"False","Direction":"Inbound"}]}`, nil},
		{"a Block going out", `{"Categories":["Private"],"Rules":[{"Action":"Block","Profile":"Any","Enabled":"True","Direction":"Outbound"}]}`, nil},
		{"no rules, no network", `{"Categories":null,"Rules":null}`, nil},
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
}
