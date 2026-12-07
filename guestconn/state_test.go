package guestconn

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/marrasen/kakel/serve"
)

// Nothing a host says of its share makes a page hold more than it should.
func FuzzShareView(f *testing.F) {
	f.Add([]byte(`{"Host":"anna","Panes":[{"ID":"a","Kind":"terminal","Cols":80,"Rows":24}]}`))
	f.Add([]byte(`{"Panes":[{"ID":"a","Cols":-1,"Rows":99999999999}]}`))
	f.Add([]byte(`{"Files":7,"Folder":"x","Panes":[{"ID":"f","Kind":"files","Folder":"/../a"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		var v serve.ShareView
		if json.Unmarshal(b, &v) != nil {
			return
		}
		var st State
		st.fromView(v)
		if len(st.Panes) > mostPanes || utf8.RuneCountInString(st.HostName) > mostTitle ||
			utf8.RuneCountInString(st.Folder) > mostTitle || st.Files > FilesChange {
			t.Fatalf("a state of %d panes, host %q, files %d", len(st.Panes), st.HostName, st.Files)
		}
		for _, p := range st.Panes {
			if p.ID == "" || len(p.ID) > serveMostID || p.Cols > mostCols || p.Rows > mostRows || p.Cols < 0 || p.Rows < 0 {
				t.Fatalf("a pane %+v", p)
			}
			if p.Folder != "" && FolderPath(p.Folder) != p.Folder {
				t.Fatalf("a folder %q", p.Folder)
			}
		}
	})
}

// A host of the kakels before links went over serve says the protocol of
// package guest: the guest is told the host is older, at once.
func TestAnOldHostIsOlder(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = c.Write([]byte("SSH-2.0-kakel_1\r\n"))
		_, _ = io.Copy(io.Discard, io.LimitReader(c, 1<<10))
		_ = c.Close()
	}()
	secret, err := ParseSecret(base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", ln.Addr().String())
	}, Options{Secret: secret, Key: key})
	var v *VersionError
	if !errors.As(err, &v) || v.Host != 1 || !v.HostOlder() {
		t.Errorf("an old host said %v", err)
	}
}

// Every window the host says reaches the page, the first also as Layout,
// Room and Cell, with what a page should not hold left out.
func TestEveryWindowReachesThePage(t *testing.T) {
	var st State
	st.fromLayout([]serve.WindowLayout{
		{Window: 0, Title: "work", Root: &serve.Node{ID: "p1", Kind: "item"}, Room: serve.Size{W: 800, H: 600}, Cell: serve.Size{W: 9, H: 19}},
		{Window: 1, Title: "logs\x1b[31m", Root: &serve.Node{ID: "p3", Kind: "item"}, Room: serve.Size{W: -1, H: 5}},
	})
	if len(st.Windows) != 2 || st.Windows[0].Title != "work" || st.Windows[1].Title != "logs[31m" {
		t.Fatalf("the windows are %+v", st.Windows)
	}
	if string(st.Layout) != string(st.Windows[0].Layout) || st.Room != (Size{800, 600}) || st.Cell != (Size{9, 19}) {
		t.Errorf("the first window is %s, %v, %v", st.Layout, st.Room, st.Cell)
	}
	if st.Windows[1].Room != (Size{}) || string(st.Windows[1].Layout) != `{"id":"p3","kind":"item"}` {
		t.Errorf("the second window is %+v", st.Windows[1])
	}
	many := make([]serve.WindowLayout, mostWindows+5)
	var lots State
	lots.fromLayout(many)
	if len(lots.Windows) != mostWindows {
		t.Errorf("%d windows held", len(lots.Windows))
	}
}
