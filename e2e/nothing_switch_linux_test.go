package e2e_test

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// nothingIssues reads the list of issues in NOTHING.md: each one's
// number, and whether it is ticked as done.
func nothingIssues(t *testing.T) map[int]bool {
	t.Helper()
	b, err := os.ReadFile("NOTHING.md")
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]bool{}
	for _, m := range regexp.MustCompile(`(?m)^- \[([ xX])\] #(\d+) `).FindAllStringSubmatch(string(b), -1) {
		n, _ := strconv.Atoi(m[2])
		out[n] = m[1] != " "
	}
	return out
}

// nothingDone are the issues ticked as done.
func nothingDone(t *testing.T) []int {
	t.Helper()
	var out []int
	for n, done := range nothingIssues(t) {
		if done {
			out = append(out, n)
		}
	}
	return out
}

// nothingListed are the issues NOTHING.md must list: the milestone's,
// and the bugs the goal found.
var nothingListed = append(numbersFrom(460, 475), 481, 482, 483)

// numbersFrom is from, from+1, … to.
func numbersFrom(from, to int) []int {
	var out []int
	for n := from; n <= to; n++ {
		out = append(out, n)
	}
	return out
}

// TestNothingStagesAreTurnedOn fails where the list of issues and the
// switches of the goal's stages say different things: an issue done
// whose stage still waits, or a stage turned on before its issues are.
func TestNothingStagesAreTurnedOn(t *testing.T) {
	issues := nothingIssues(t)
	for _, n := range nothingListed {
		if _, ok := issues[n]; !ok {
			t.Errorf("NOTHING.md doesn't list #%d", n)
		}
	}
	for _, s := range nothingStages() {
		for _, why := range switchedWrong(s, issues) {
			t.Error(why)
		}
	}
}

// switchedWrong says what is wrong with the switch of s, going by the
// issues done.
func switchedWrong(s nothingStage, issues map[int]bool) []string {
	var out []string
	waits := []int{}
	for _, n := range s.needs {
		done, ok := issues[n]
		if !ok {
			out = append(out, "the stage "+s.name+" needs #"+strconv.Itoa(n)+", which NOTHING.md doesn't list")
		}
		if !done {
			waits = append(waits, n)
		}
	}
	switch {
	case s.on && len(waits) > 0:
		out = append(out, "the stage "+s.name+" is on, and NOTHING.md doesn't tick its issues as done: "+numbers(waits))
	case !s.on && len(waits) == 0:
		out = append(out, "the stage "+s.name+" still waits, and NOTHING.md ticks all its issues as done: "+numbers(s.needs)+". Set its on: true")
	}
	return out
}

// numbers writes issues as "#462, #466".
func numbers(issues []int) string {
	s := ""
	for i, n := range issues {
		if i > 0 {
			s += ", "
		}
		s += "#" + strconv.Itoa(n)
	}
	return s
}

// TestNothingSwitchIsChecked tries the check on stages switched wrong.
func TestNothingSwitchIsChecked(t *testing.T) {
	issues := map[int]bool{1: true, 2: true, 3: false}
	for _, c := range []struct {
		needs []int
		on    bool
		wrong bool
	}{
		{nil, true, false},
		{[]int{1, 2}, true, false},
		{[]int{1, 3}, false, false},
		{[]int{1, 2}, false, true}, // done, and it still waits
		{[]int{1, 3}, true, true},  // on before #3
		{[]int{4}, false, true},    // no such issue
	} {
		if got := switchedWrong(nothingStage{name: "x", needs: c.needs, on: c.on}, issues); (len(got) > 0) != c.wrong {
			t.Errorf("needs %v, on %v: %q", c.needs, c.on, got)
		}
	}
	if s := nothingStages(); !slices.ContainsFunc(s, func(s nothingStage) bool { return s.on }) {
		t.Error("no stage runs at all")
	}
}

// TestNothingIssuesOnGitHub asks GitHub whether the issues that a stage
// still waits for are open: one closed there and not ticked in
// NOTHING.md leaves a stage waiting that should be on, or tried. It
// needs gh, and a token where it runs in GitHub Actions
// (KAKEL_E2E_GITHUB=1 says it must be checked). Elsewhere, without gh
// or a sign-in, it says that this was not checked, and skips.
func TestNothingIssuesOnGitHub(t *testing.T) {
	must := os.Getenv("KAKEL_E2E_GITHUB") != ""
	notChecked := func(why string, args ...any) {
		t.Helper()
		if must {
			t.Fatalf("NOT CHECKED whether GitHub has closed an issue a stage waits for: "+why, args...)
		}
		t.Skipf("NOT CHECKED whether GitHub has closed an issue a stage waits for: "+why, args...)
	}
	if _, err := exec.LookPath("gh"); err != nil {
		notChecked("no gh: %v", err)
	}
	issues := nothingIssues(t)
	var waits []int
	for _, s := range nothingStages() {
		for _, n := range s.needs {
			if !issues[n] && !slices.Contains(waits, n) {
				waits = append(waits, n)
			}
		}
	}
	slices.Sort(waits)
	// Always kakel's own: a fork's issues say nothing of these.
	repo := "marrasen/kakel"
	for _, n := range waits {
		out, err := exec.Command("gh", "api", "repos/"+repo+"/issues/"+strconv.Itoa(n), "--jq", ".state").CombinedOutput()
		if err != nil {
			notChecked("gh api, for #%d: %v: %s", n, err, strings.TrimSpace(string(out)))
		}
		switch state := strings.TrimSpace(string(out)); state {
		case "open":
		case "closed":
			t.Errorf("#%d is closed on GitHub, and NOTHING.md doesn't tick it as done: tick it, and turn on the stages it was the last of", n)
		default:
			t.Errorf("GitHub says #%d is %q", n, state)
		}
	}
	t.Logf("asked GitHub about the issues stages wait for: %s", numbers(waits))
}
