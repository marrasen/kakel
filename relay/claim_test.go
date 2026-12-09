package relay

import "testing"

// A claim made reads back as itself, typed sloppily too.
func TestAClaimReadsBack(t *testing.T) {
	claim := NewClaim()
	code, got, err := ParseCodeClaim("ab12-cd34+" + claim)
	if err != nil || code != "AB12-CD34" || got != claim {
		t.Fatalf("ParseCodeClaim = %q, %q, %v; want AB12-CD34, %q", code, got, err, claim)
	}
	if _, got, err := ParseCodeClaim("AB12CD34 + abcd efgh jkmn"); err != nil || got != "ABCD-EFGH-JKMN" {
		t.Errorf("a claim typed with spaces = %q, %v", got, err)
	}
	if code, got, err := ParseCodeClaim("AB12-CD34"); err != nil || code != "AB12-CD34" || got != "" {
		t.Errorf("a code alone = %q, %q, %v", code, got, err)
	}
	for _, bad := range []string{"AB12-CD34+", "AB12-CD34+ABCD", "AB12-CD34+ABCD-EFGH-JKMN-P", "AB12-CD34+ABCD-EFGH-JK!N"} {
		if _, _, err := ParseCodeClaim(bad); err == nil {
			t.Errorf("ParseCodeClaim(%q) took it", bad)
		}
	}
}

// A link carries its claim only when asked to, so an address kept never holds it.
func TestALinksClaimIsLeftOutOfItsAddress(t *testing.T) {
	u, err := ParseURL("https://relay.example/k/" + NewSecret())
	if err != nil {
		t.Fatal(err)
	}
	l := Link{Relay: u, Code: "AB12-CD34", Claim: "ABCD-EFGH-JKMN"}
	if got, want := l.String(), u.String()+"#AB12-CD34"; got != want {
		t.Errorf("String = %q, want %q", got, want)
	}
	back, err := ParseLink(l.WithClaim())
	if err != nil || back.String() != l.String() || back.Claim != l.Claim {
		t.Errorf("ParseLink(WithClaim) = %s with claim %q, %v; want %s with %q", back, back.Claim, err, l, l.Claim)
	}
	if (Link{Relay: u, Code: "AB12-CD34"}).WithClaim() != l.String() {
		t.Error("WithClaim with no claim is not String")
	}
}
