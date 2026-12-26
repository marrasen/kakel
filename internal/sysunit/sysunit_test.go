package sysunit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuote(t *testing.T) {
	if q := Quote(`a"b$c%d\e`); q != `"a\"b$$c%%d\\e"` {
		t.Errorf("quoted %s", q)
	}
	if e := ExecStart("/opt/k 1/k", []string{"-a", "b c"}); e != `"/opt/k 1/k" "-a" "b c"` {
		t.Errorf("ExecStart %s", e)
	}
}

func TestStrip(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"-install -x 1", "-x 1"},
		{"--install -x 1", "-x 1"},
		{"-install=false -x", "-install=false -x"},
		{"-name n -x", "-x"},
		{"-name=n -x", "-x"},
		{"--name=n -x", "-x"},
		{"--name n -x", "-x"},
		{"-dir=x -x", "-x"},
		{"-x -- -install -name n", "-x -- -install -name n"},
		{"-installer -names", "-installer -names"},
	} {
		got := strings.Join(Strip(strings.Fields(c.in), []string{"install"}, []string{"name", "dir"}), " ")
		if got != c.want {
			t.Errorf("Strip(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestUserDir(t *testing.T) {
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	if u, err := UserDir(); err != nil || u != filepath.Join(d, "systemd", "user") {
		t.Errorf("UserDir %q %v", u, err)
	}
	t.Setenv("XDG_CONFIG_HOME", "relative")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	if u, err := UserDir(); err != nil || u != filepath.Join(home, ".config", "systemd", "user") {
		t.Errorf("UserDir with a relative XDG_CONFIG_HOME: %q %v", u, err)
	}
}

func TestWordsReadsWhatExecStartWrote(t *testing.T) {
	for _, in := range [][]string{
		{"/opt/kakel/kakel", "-serve"},
		{"/opt/kakel/kakel", "-offer-port", "SSH=127.0.0.1:22", "-show", `a "b" \c`, "50%", "$HOME", ""},
	} {
		got, ok := Words(ExecStart(in[0], in[1:]))
		if !ok || strings.Join(got, "\x00") != strings.Join(in, "\x00") {
			t.Errorf("Words(ExecStart(%q)) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "/usr/bin/kakel -serve", `"/a"b`, `"/a`} {
		if got, ok := Words(in); ok {
			t.Errorf("Words(%q) = %q, but ExecStart can't have written it", in, got)
		}
	}
}
