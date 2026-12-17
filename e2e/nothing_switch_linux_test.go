package e2e_test

import (
	"os"
	"regexp"
	"slices"
	"strconv"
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

// TestNothingStagesAreTurnedOn fails where the list of issues and the
// switches of the goal's stages say different things: an issue done
// whose stage still waits, or a stage turned on before its issues are.
func TestNothingStagesAreTurnedOn(t *testing.T) {
	issues := nothingIssues(t)
	for n := 460; n <= 475; n++ {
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
