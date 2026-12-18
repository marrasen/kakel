package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// What Windows' firewall says of kakel, read through PowerShell: built
// and read here, on every system, so the tests see the exact script and
// read sample answers anywhere. hubfirewall_windows.go runs it.

// psQuote is s as a PowerShell string literal: in single quotes, where
// nothing is expanded, with each ' doubled. A path with spaces, $ or `
// stays one literal, and can't end the string early.
func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// firewallScript asks Windows, in one run, which categories the
// networks with a way out to the internet have, and the inbound rules
// that name the program exe: each rule's action, profiles, whether it is
// on, and its direction. It prints one line of JSON.
func firewallScript(exe string) string {
	return "$ErrorActionPreference = 'SilentlyContinue'\n" +
		"$c = @(Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -eq 'Internet' -or $_.IPv6Connectivity -eq 'Internet' } | " +
		"ForEach-Object { [string]$_.NetworkCategory })\n" +
		"$r = @(Get-NetFirewallApplicationFilter -Program " + psQuote(exe) + " | Get-NetFirewallRule | " +
		"ForEach-Object { [pscustomobject]@{ Action = [string]$_.Action; Profile = [string]$_.Profile; " +
		"Enabled = [string]$_.Enabled; Direction = [string]$_.Direction } })\n" +
		"ConvertTo-Json -Compress -Depth 4 -InputObject ([pscustomobject]@{ Categories = $c; Rules = $r })"
}

// fwRule is one firewall rule that names kakel.
type fwRule struct {
	Action, Profile, Enabled, Direction string
}

// fwSaid is what firewallScript printed: the current networks'
// categories, and the rules for kakel.
type fwSaid struct {
	Categories []string
	Rules      []fwRule
}

// parseFirewall reads what firewallScript printed. PowerShell 5 writes
// an array of one as the thing alone, and an array of none as null, and
// may wrap an array in {"value": […]}: each is read as a list.
func parseFirewall(out string) (fwSaid, error) {
	var raw struct {
		Categories json.RawMessage
		Rules      json.RawMessage
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return fwSaid{}, errors.New("PowerShell printed nothing")
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return fwSaid{}, fmt.Errorf("PowerShell printed what isn't JSON: %w", err)
	}
	var said fwSaid
	if err := psList(raw.Categories, &said.Categories); err != nil {
		return fwSaid{}, fmt.Errorf("the networks' categories: %w", err)
	}
	if err := psList(raw.Rules, &said.Rules); err != nil {
		return fwSaid{}, fmt.Errorf("the firewall's rules: %w", err)
	}
	return said, nil
}

// psList reads raw, a list as PowerShell writes one, into out, a
// pointer to a slice.
func psList[T any](raw json.RawMessage, out *[]T) error {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil
	}
	if strings.HasPrefix(s, "[") {
		return json.Unmarshal(raw, out)
	}
	if strings.HasPrefix(s, "{") {
		var wrapped struct {
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(raw, &wrapped); err == nil && strings.HasPrefix(strings.TrimSpace(string(wrapped.Value)), "[") {
			return json.Unmarshal(wrapped.Value, out)
		}
	}
	var one T
	if err := json.Unmarshal(raw, &one); err != nil {
		return err
	}
	*out = []T{one}
	return nil
}

// The firewall's profiles, as flags: what a rule's Profile holds.
const (
	fwDomain  = 1
	fwPrivate = 2
	fwPublic  = 4
	fwAny     = fwDomain | fwPrivate | fwPublic
)

// fwProfiles is the profiles a rule's Profile names: "Any", "Private",
// "Domain, Private", or the flags as a number.
func fwProfiles(s string) int {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		if n == 0 {
			return fwAny
		}
		return n & fwAny
	}
	p := 0
	for part := range strings.SplitSeq(s, ",") {
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "any", "":
			p |= fwAny
		case "domain":
			p |= fwDomain
		case "private":
			p |= fwPrivate
		case "public":
			p |= fwPublic
		}
	}
	return p
}

// fwCategory is the profile of a network's category: Public, Private,
// or DomainAuthenticated (Domain), as a name or as Windows' number.
func fwCategory(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "public", "0":
		return fwPublic
	case "private", "1":
		return fwPrivate
	case "domainauthenticated", "domain", "2":
		return fwDomain
	}
	return 0
}

// The words for what keeps the others from the hub on Windows.
const (
	fwPublicWords = "Windows calls this computer's network Public, and lets nothing in from it. If it is your home's, " +
		"open Settings › Network & internet › its connection, and set the network profile to Private."
	fwBlockWords = "Windows Firewall blocks kakel: a No was given earlier. Open Windows Security › Firewall & network protection › " +
		"Allow an app through firewall, and tick kakel for Private networks."
)

// firewallWords says what in said keeps the others out. A network
// Windows calls Public lets nothing in. A rule that blocks kakel counts
// only where it applies: for the current network's profile, or, on a
// Public one, for Private, which the person is told to set it to. Allow
// kakel on Private alone, and Windows writes a Block for Public: that is
// no No on a Private network. In Windows' firewall a Block beats an
// Allow for the same traffic, so a Block that applies is a real one.
func firewallWords(said fwSaid) []string {
	var out []string
	want := 0
	public := false
	for _, c := range said.Categories {
		switch p := fwCategory(c); p {
		case fwPublic:
			public = true
			want |= fwPrivate
		case 0:
		default:
			want |= p
		}
	}
	if want == 0 {
		// No network out to the internet now, or one of a category not
		// known: the home's would be made Private.
		want = fwPrivate
	}
	if public {
		out = append(out, fwPublicWords)
	}
	for _, r := range said.Rules {
		if !strings.EqualFold(r.Enabled, "True") || !strings.EqualFold(r.Direction, "Inbound") || !strings.EqualFold(r.Action, "Block") {
			continue
		}
		if fwProfiles(r.Profile)&want != 0 {
			out = append(out, fwBlockWords)
			break
		}
	}
	return out
}
