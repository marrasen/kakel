package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// What Windows' firewall says of kakel, read through PowerShell: built
// and read here, on every system, so the tests see the exact script and
// read sample answers anywhere. hubfirewall_windows.go runs it.

// psQuote is s as a PowerShell string literal: in single quotes, where
// nothing is expanded, with each single quote doubled. PowerShell takes
// ‘ ’ ‚ and ‛ (U+2018 to U+201B) as single quotes too, so each of those
// is doubled as well, as PowerShell's own EscapeSingleQuotedStringContent
// does. A path with spaces, $ or ` stays one literal, and can't end the
// string early.
func psQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		switch r {
		case '\'', '\u2018', '\u2019', '\u201a', '\u201b':
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// psProgramFilter is the firewall's program filters for exe. Microsoft's
// documentation says -Program takes no wildcards; a path that holds a
// wildcard's characters is matched with -eq all the same, so that no
// version that reads it as one finds another program's rules or none.
func psProgramFilter(exe string) string {
	if strings.ContainsAny(exe, "[]*?") {
		return "Get-NetFirewallApplicationFilter | Where-Object { $_.Program -eq " + psQuote(exe) + " }"
	}
	return "Get-NetFirewallApplicationFilter -Program " + psQuote(exe)
}

// firewallScript asks Windows, in one run, which categories the
// networks with a way out to the internet have, the connection that
// holds the address lan (what the router forwards to; "" for none
// known) with its category, and the inbound rules that name the program
// exe: each rule's action, profiles, whether it is on, and its
// direction. It prints one line of JSON.
func firewallScript(exe, lan string) string {
	script := "$ErrorActionPreference = 'SilentlyContinue'\n" +
		"$c = @(Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -eq 'Internet' -or $_.IPv6Connectivity -eq 'Internet' } | " +
		"ForEach-Object { [string]$_.NetworkCategory })\n" +
		"$l = $null\n"
	if lan != "" {
		script += "$i = Get-NetIPAddress -IPAddress " + psQuote(lan) + " | Select-Object -First 1\n" +
			"if ($i) { $p = Get-NetConnectionProfile -InterfaceIndex $i.InterfaceIndex | Select-Object -First 1; " +
			"if ($p) { $l = [pscustomobject]@{ Name = [string]$p.Name; Alias = [string]$p.InterfaceAlias; Category = [string]$p.NetworkCategory } } }\n"
	}
	return script +
		"$r = @(" + psProgramFilter(exe) + " | Get-NetFirewallRule | " +
		"ForEach-Object { [pscustomobject]@{ Action = [string]$_.Action; Profile = [string]$_.Profile; " +
		"Enabled = [string]$_.Enabled; Direction = [string]$_.Direction } })\n" +
		"ConvertTo-Json -Compress -Depth 4 -InputObject ([pscustomobject]@{ Categories = $c; Lan = $l; Rules = $r })"
}

// fwRule is one firewall rule that names kakel.
type fwRule struct {
	Action, Profile, Enabled, Direction string
}

// fwLan is the connection the hub's home address is on: the network's
// name, the connection's (as Wi-Fi), and the network's category.
type fwLan struct {
	Name, Alias, Category string
}

// fwSaid is what firewallScript printed: the current networks'
// categories, the hub's own connection when known, and the rules for
// kakel.
type fwSaid struct {
	Categories []string
	Lan        *fwLan
	Rules      []fwRule
}

// parseFirewall reads what firewallScript printed. PowerShell 5 writes
// an array of one as the thing alone, and an array of none as null, and
// may wrap an array in {"value": […]}: each is read as a list.
func parseFirewall(out string) (fwSaid, error) {
	var raw struct {
		Categories json.RawMessage
		Lan        json.RawMessage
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
	var lan []fwLan
	if err := psList(raw.Lan, &lan); err != nil {
		return fwSaid{}, fmt.Errorf("the hub's connection: %w", err)
	}
	if len(lan) > 0 {
		said.Lan = &lan[0]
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

// fwBlockWords are the words for a No given to the firewall earlier.
const fwBlockWords = "Windows Firewall blocks kakel: a No was given earlier. Open Windows Security › Firewall & network protection › " +
	"Allow an app through firewall, and tick kakel for Private networks."

// fwPublicWords are the words for the hub's own network, which Windows
// calls Public, named by its name and its connection's.
func fwPublicWords(lan fwLan) string {
	what, conn := "the network", "its connection"
	if lan.Name != "" {
		what = "the network “" + lan.Name + "”"
	}
	if lan.Alias != "" {
		what += " on " + lan.Alias
		conn = lan.Alias
	}
	return "Windows calls " + what + " Public, and lets nothing in from it. If it is your home's, " +
		"open Settings › Network & internet › " + conn + ", and set the network profile to Private."
}

// fwOn reports whether r is on, and lets in or blocks as action says.
func fwOn(r fwRule, action string) bool {
	return strings.EqualFold(r.Enabled, "True") && strings.EqualFold(r.Direction, "Inbound") && strings.EqualFold(r.Action, action)
}

// firewallWords says what in said keeps the others out. The hub's own
// network, the one the router forwards to, lets nothing in when Windows
// calls it Public, unless a rule that is on lets kakel in on Public: only
// then is Public said, naming the connection. Another network Public, as
// a VPN's, says nothing of the home's. A rule that blocks kakel counts
// only where it applies: for the hub's network's profile (or, when that
// isn't known, the profiles of the networks out to the internet), or, on
// a Public one, for Private, which the person is told to set it to.
// Allow kakel on Private alone, and Windows writes a Block for Public:
// that is no No on a Private network. In Windows' firewall a Block beats
// an Allow for the same traffic, so a Block that applies is a real one.
func firewallWords(said fwSaid) []string {
	allowPublic := slices.ContainsFunc(said.Rules, func(r fwRule) bool {
		return fwOn(r, "Allow") && fwProfiles(r.Profile)&fwPublic != 0
	})
	// as is the profile a network of category c is seen through: a
	// Public one that lets nothing in is to be made Private.
	as := func(c int) int {
		if c == fwPublic && !allowPublic {
			return fwPrivate
		}
		return c
	}
	var out []string
	want := 0
	if said.Lan != nil && fwCategory(said.Lan.Category) != 0 {
		c := fwCategory(said.Lan.Category)
		if c == fwPublic && !allowPublic {
			out = append(out, fwPublicWords(*said.Lan))
		}
		want = as(c)
	} else {
		for _, c := range said.Categories {
			want |= as(fwCategory(c))
		}
	}
	if want == 0 {
		// No network out to the internet now, or one of a category not
		// known: the home's would be made Private.
		want = fwPrivate
	}
	for _, r := range said.Rules {
		if fwOn(r, "Block") && fwProfiles(r.Profile)&want != 0 {
			out = append(out, fwBlockWords)
			break
		}
	}
	return out
}
