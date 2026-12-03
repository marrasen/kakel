package jail

import (
	"testing"
)

// Names are taken apart as each system would take them, so what Windows
// does with a name is tested on every system.
func TestSplitKeepsEveryNameInside(t *testing.T) {
	type want struct {
		name, rel string
		bad       bool
	}
	cases := []struct {
		p       string
		windows bool
		single  bool
		want    want
	}{
		// The top, however it is said.
		{p: "/", want: want{"", "", false}},
		{p: "", want: want{"", "", false}},
		{p: "/..", want: want{"", "", false}},
		{p: "/../../..", want: want{"", "", false}},
		{p: ".", want: want{"", "", false}},
		// A folder, and a name in it.
		{p: "/Photos", want: want{"Photos", ".", false}},
		{p: "/Photos/", want: want{"Photos", ".", false}},
		{p: "/Photos/a/b.jpg", want: want{"Photos", "a/b.jpg", false}},
		{p: "Photos/a.jpg", want: want{"Photos", "a.jpg", false}},
		// Up and out is the top, and then the name after it.
		{p: "/Photos/../../etc/passwd", want: want{"etc", "passwd", false}},
		{p: "/Photos/a/../../Other/x", want: want{"Other", "x", false}},
		{p: "//server/share/x", want: want{"server", "share/x", false}},
		// An absolute path of the host's is a folder name nobody has.
		{p: "/home/someone/.ssh/id_ed25519", want: want{"home", "someone/.ssh/id_ed25519", false}},
		// One folder is the top itself.
		{p: "/../../etc/passwd", single: true, want: want{"", "etc/passwd", false}},
		{p: "/", single: true, want: want{"", ".", false}},

		// Not Windows: a backslash and a colon are letters of a name.
		{p: `/Photos/a\..\..\b`, want: want{"Photos", `a\..\..\b`, false}},
		{p: `/Photos/C:x`, want: want{"Photos", `C:x`, false}},

		// Windows: a backslash, a drive, a stream, a device, and a name
		// that ends in a dot or a space are refused.
		{p: `/Photos/a\..\..\b`, windows: true, want: want{bad: true}},
		{p: `/Photos/..\secret`, windows: true, want: want{bad: true}},
		{p: `/Photos/C:/Windows`, windows: true, want: want{bad: true}},
		{p: `/Photos/C:`, windows: true, want: want{bad: true}},
		{p: `/Photos/\\server\share\x`, windows: true, want: want{bad: true}},
		{p: `/Photos/a.txt:secret`, windows: true, want: want{bad: true}},
		{p: `/Photos/a.txt::$DATA`, windows: true, want: want{bad: true}},
		{p: `/Photos/con`, windows: true, want: want{bad: true}},
		{p: `/Photos/CON.txt`, windows: true, want: want{bad: true}},
		{p: `/Photos/a/NuL`, windows: true, want: want{bad: true}},
		{p: `/Photos/com1.log`, windows: true, want: want{bad: true}},
		{p: `/Photos/LPT9`, windows: true, want: want{bad: true}},
		{p: `/Photos/COM¹`, windows: true, want: want{bad: true}},
		{p: `/Photos/conin$`, windows: true, want: want{bad: true}},
		{p: `/Photos/aux .txt`, windows: true, want: want{bad: true}},
		{p: `/Photos/.. `, windows: true, want: want{bad: true}},
		{p: `/Photos/... `, windows: true, want: want{bad: true}},
		{p: `/Photos/...`, windows: true, want: want{bad: true}},
		{p: `/Photos/a./b`, windows: true, want: want{bad: true}},
		{p: `/Photos/a /b`, windows: true, want: want{bad: true}},
		{p: `/Photos/a*`, windows: true, want: want{bad: true}},
		{p: `/Photos/a?`, windows: true, want: want{bad: true}},
		{p: "/Photos/a\x01b", windows: true, want: want{bad: true}},
		{p: `/../C:/Windows`, windows: true, single: true, want: want{bad: true}},
		{p: `C:\Windows`, windows: true, single: true, want: want{bad: true}},
		// What is fine there is fine.
		{p: `/Photos/a/b.jpg`, windows: true, want: want{"Photos", `a\b.jpg`, false}},
		{p: `/Photos/console.txt`, windows: true, want: want{"Photos", `console.txt`, false}},
		{p: `/Photos/COM10`, windows: true, want: want{"Photos", `COM10`, false}},
		{p: `/Photos/.hidden`, windows: true, want: want{"Photos", `.hidden`, false}},
	}
	for _, c := range cases {
		name, rel, err := split(c.p, c.single, c.windows)
		if c.want.bad {
			if err == nil {
				t.Errorf("split(%q, windows %v) = %q, %q; want refused", c.p, c.windows, name, rel)
			}
			continue
		}
		if err != nil || name != c.want.name || rel != c.want.rel {
			t.Errorf("split(%q, windows %v) = %q, %q, %v; want %q, %q", c.p, c.windows, name, rel, err, c.want.name, c.want.rel)
		}
	}
}

// A link read out leads down from where it stands, or reads as not there.
func TestOnlyALinkThatLeadsDownIsReadOut(t *testing.T) {
	for to, ok := range map[string]bool{
		"a.txt":                  true,
		"sub/a.txt":              true,
		"/etc/passwd":            false,
		"../outside":             false,
		"a/../../outside":        false,
		"a/..":                   false,
		`..\outside`:             false,
		`a\..\..\outside`:        false,
		`C:\Windows`:             false,
		`C:Windows`:              false,
		`\\server\share`:         false,
		`\??\C:\Users`:           false,
		`\Windows`:               false,
		"":                       false,
		"//server/share/x":       false,
		"sub/./a.txt":            true,
		"file:///etc/passwd":     false,
		"name-with-colon:stream": false,
	} {
		if got := leadsDown(to); got != ok {
			t.Errorf("leadsDown(%q) = %v, want %v", to, got, ok)
		}
	}
}

// Folders are named at the top each its own way, and no two alike.
func TestFoldersAreNamedApart(t *testing.T) {
	got := Named([]Folder{
		{Path: "/home/anna/Photos"},
		{Path: "/mnt/photos/"},
		{Path: `C:\Users\anna\Photos`},
		{Path: `D:\`},
		{Path: "/"},
		{Name: "Work", Path: "/srv/x"},
		{Name: "a\u202ecod.exe", Path: "/srv/y"},
		{Name: "..", Path: "/srv/z"},
		{Name: "trailing. ", Path: "/srv/w"},
		{Name: "a/b:c", Path: "/srv/v"},
	})
	want := []string{"Photos", "photos (2)", "Photos (3)", "D", "Folder", "Work", "acod.exe", "Folder (2)", "trailing", "a_b_c"}
	for i, f := range got {
		if f.Name != want[i] {
			t.Errorf("folder %d named %q, want %q", i, f.Name, want[i])
		}
	}
	if err := checkNames(got); err != nil {
		t.Errorf("the names made do not pass: %v", err)
	}
	// Names Set refuses, which leave nothing shared.
	for _, bad := range [][]Folder{
		{{Name: "", Path: "/a"}, {Name: "b", Path: "/b"}},
		{{Name: "a", Path: "/a"}, {Name: "a", Path: "/b"}},
		{{Name: "..", Path: "/a"}},
		{{Name: `a\b`, Path: "/a"}},
		{{Name: "C:", Path: "/a"}},
	} {
		if checkNames(bad) == nil {
			t.Errorf("names %+v were taken", bad)
		}
	}
}
