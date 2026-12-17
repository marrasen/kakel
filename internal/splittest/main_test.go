package main

import (
	"fmt"
	"regexp"
	"slices"
	"testing"
)

func TestOnlyTestsAreTaken(t *testing.T) {
	got := testNames("a word from TestMain\r\nTestA\r\nBenchmarkB\r\nExampleC\r\nFuzzD\r\n")
	if want := []string{"TestA", "ExampleC", "FuzzD"}; !slices.Equal(got, want) {
		t.Errorf("got %q, not %q", got, want)
	}
}

// Each test runs in one part, also one whose name begins another's.
func TestEachTestRunsOnce(t *testing.T) {
	for _, count := range []int{1, 7, 8, 9, 120} {
		var names []string
		for i := range count {
			names = append(names, fmt.Sprint("Test", i))
		}
		parts := split(names, 8)
		for _, name := range names {
			runs := 0
			for _, part := range parts {
				if regexp.MustCompile(pattern(part)).MatchString(name) {
					runs++
				}
			}
			if runs != 1 {
				t.Errorf("%s of %d runs %d times", name, count, runs)
			}
		}
	}
}

// What one run picks with -run and another leaves out with -skip is every
// test, once.
func TestRunAndSkipAreEachOthersRest(t *testing.T) {
	run, err := picker("Browser|Tab$", "")
	if err != nil {
		t.Fatal(err)
	}
	skip, err := picker("", "Browser|Tab$")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"TestInABrowser": true, "TestATab": true, "TestTabs": false, "TestA": false} {
		if run(name) != want || skip(name) == want {
			t.Errorf("%s: run %v, skip %v", name, run(name), skip(name))
		}
	}
}

func TestSlowOnesAreDealtFirst(t *testing.T) {
	got := split(first([]string{"TestA", "TestSlowB", "TestC", "TestSlowD"}, regexp.MustCompile("Slow")), 2)
	if want := [][]string{{"TestSlowB", "TestA"}, {"TestSlowD", "TestC"}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("got %q, not %q", got, want)
	}
}
