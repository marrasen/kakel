package jail

import (
	"errors"
	"fmt"
	"path"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/text/unicode/norm"
)

// onWindows says names are taken as Windows takes them. A variable so the
// tests can ask what a name would be there.
var onWindows = runtime.GOOS == "windows"

// errDenied is a request that what the client may do does not allow, or
// a name it may not have.
var errDenied = sftp.ErrSSHFxPermissionDenied

// errBadName refuses a name a client gives that could hide what it is.
var errBadName = errors.New("name not allowed")

// split is a client's path as the name of the folder it is in and the
// name inside that folder: "." for the folder itself. With single, the
// one folder is the top, and its name is empty. Without, the path "/" is
// the top above every folder, said as no name and no rel.
//
// The path is made whole and clean first, so no ".." is left that leads
// above the top, and os.Root refuses whatever else would.
func split(p string, single, windows bool) (name, rel string, err error) {
	clean := path.Clean("/" + p)
	if single {
		rel, err = local(clean, windows)
		return "", rel, err
	}
	if clean == "/" {
		return "", "", nil
	}
	name, rest, _ := strings.Cut(clean[1:], "/")
	rel, err = local(rest, windows)
	return name, rel, err
}

// local is the rest of a client's clean path as a name inside a folder:
// "." for the folder itself.
//
// On Windows a separator the client's slashes are not, a drive, a stream
// and a device are all refused, as is a name Windows would take as
// another: one ending in a dot or a space, which it drops, so ".. " is
// "..".
func local(rest string, windows bool) (string, error) {
	rel := strings.Trim(rest, "/")
	if rel == "" {
		return ".", nil
	}
	if windows {
		for part := range strings.SplitSeq(rel, "/") {
			if !windowsName(part) {
				return "", errDenied
			}
		}
		return strings.ReplaceAll(rel, "/", `\`), nil
	}
	// Away from Windows a slash is the separator os.Root takes.
	return rel, nil
}

// windowsName reports whether part is a name Windows takes as it is
// written: none of the characters it gives a meaning, no device, and no
// dot or space at the end.
func windowsName(part string) bool {
	if part == "" || strings.ContainsAny(part, `\:*?"<>|`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return false
	}
	for _, r := range part {
		if r < 0x20 {
			return false
		}
	}
	stem, _, _ := strings.Cut(part, ".")
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if len(stem) >= 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) {
		switch stem[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

// topName reports whether name may name a folder at the top.
func topName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\:`) && goodName(name)
}

// goodName reports whether name may be given to a file or a folder the
// client makes: none that could show the host something else than it is,
// as invoice<right-to-left>fdp.exe reads as invoicexe.pdf. It is a name
// Plain leaves as it is: no control characters, which a terminal or a
// log takes as orders; nothing that is not seen, or turns text round; no
// more than two marks on a letter; no space but the plain one, and that
// neither first, last, nor two together, so no run of them pushes the
// end of a name out of sight. Nor does it end in a dot, which Windows
// takes off, and it is written in Unicode's one composed way (NFC), so
// no two names that look the same are two files.
func goodName(name string) bool {
	return utf8.ValidString(name) && name == Plain(name, utf8.RuneCountInString(name)) &&
		!strings.HasSuffix(name, ".") && norm.NFC.IsNormalString(name)
}

// shown is a client's path as it is told of: whole, from the top.
func shown(p string) string { return path.Clean("/" + p) }

// Plain is text the far end chose as it may be shown in a dialog, a
// title, or the Window Log: on one line, at most most characters, and
// with nothing in it that is acted on rather than read. It is serve.Plain
// for a line, less the characters that turn the direction of text round
// or show nothing, which can make a name read as another, and less the
// marks that pile up on a letter, or stand on none. Text with nothing to
// see is empty.
func Plain(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cc, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r), unseen(r):
			return -1
		case unicode.Is(unicode.Co, r), unicode.Is(unicode.Cs, r):
			return utf8.RuneError
		}
		return r
	}, s)
	// How many marks the letter before has, and a space takes none.
	marks := mostMarks
	s = strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			marks = mostMarks
		case !unicode.Is(unicode.M, r):
			marks = 0
		case marks == mostMarks:
			return -1
		default:
			marks++
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > most {
		s = strings.TrimSpace(string([]rune(s)[:most]))
	}
	return s
}

// mostMarks is how many marks a letter may have.
const mostMarks = 2

// unseen reports whether a character is drawn as nothing: those Unicode
// has a program without a use for them draw so, its
// Default_Ignorable_Code_Point, and two that fonts have as blanks.
func unseen(r rune) bool {
	const brailleBlank, nullNotehead = 0x2800, 0x1d159
	return unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) ||
		r == brailleBlank || r == nullNotehead
}

// mostFolderName is how many characters a name made for a folder keeps.
const mostFolderName = 64

// Named is folders each with a name of its own at the top, as Set takes
// them: its own name made good, or the last part of its path where it has
// none; "Folder" where that leaves nothing; and " (2)", " (3)" after a
// name another has already, in any case, so no two differ by case alone.
func Named(folders []Folder) []Folder {
	out := slices.Clone(folders)
	taken := map[string]bool{}
	for i, f := range out {
		name := f.Name
		if name == "" {
			name = lastPart(f.Path)
		}
		name = goodFolderName(name)
		named := name
		for n := 2; taken[strings.ToLower(named)]; n++ {
			named = fmt.Sprintf("%s (%d)", name, n)
		}
		taken[strings.ToLower(named)] = true
		out[i].Name = named
	}
	return out
}

// lastPart is the last part of a path on any system: the folder's own
// name, or the drive's letter for the top of a drive.
func lastPart(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	return strings.TrimSuffix(p, ":")
}

// goodFolderName is name as topName takes it, or "Folder".
func goodFolderName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:`, r) {
			return '_'
		}
		return r
	}, name)
	name = norm.NFC.String(Plain(name, mostFolderName))
	name = strings.TrimRight(name, ". ")
	if !topName(name) {
		return "Folder"
	}
	return name
}
