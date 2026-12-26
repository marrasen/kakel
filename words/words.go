// Package words writes numbers and names the way kakel says them to
// people, the same in the window and in what the program reports.
package words

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Count writes n things, with the plural where it takes one.
func Count(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// ManyOf writes a number and the word for it, for a word whose plural
// is not an added s.
func ManyOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Duration writes a length of time in the largest whole unit it comes
// to: "1 hour", "90 minutes", "45 seconds".
func Duration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return Count(int(d/time.Hour), "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return Count(int(d/time.Minute), "minute")
	}
	return Count(int(d/time.Second), "second")
}

// Size writes a size in bytes the way a person reads it.
func Size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, i := float64(n), 0
	for v >= unit && i < 4 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %cB", v, "KMGT"[i-1])
}

// UpperFirst capitalises the first letter of s, unless it is kakel's,
// which is lower case everywhere.
func UpperFirst(s string) string {
	if first, _, _ := strings.Cut(s, " "); s == "" || first == "kakel" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Ago writes how long ago something was, short, as a card says it:
// "just now", "5 min ago", "3 h ago", "2 days ago".
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + " days ago"
}

// And writes names in a sentence: "a", "a and b", "a, b and c".
func And(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
