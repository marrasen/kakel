//go:build !js

package relay

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
)

func TestAPipeCarriesStandardInputToTheWindow(t *testing.T) {
	_, u := started(t)
	code := NewCode()
	l, _ := hosted(t, u, code, NewToken())
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(c, c)
		_ = c.Close()
	}()
	in, feed := io.Pipe()
	back, out := io.Pipe()
	link := Link{Relay: u, Code: code}.String()
	done := make(chan error, 1)
	go func() {
		done <- Pipe(context.Background(), []string{"-relay-pipe", "-proxy", "none", link}, in, out, io.Discard)
	}()
	go func() { _, _ = feed.Write([]byte("hello")) }()
	got := make([]byte, 5)
	if _, err := io.ReadFull(back, got); err != nil || string(got) != "hello" {
		t.Fatalf("came back %q, %v", got, err)
	}
	// Standard input ending, as ssh ending does, ends the pipe.
	_ = feed.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAPipeWithNoLinkSaysHowToGiveOne(t *testing.T) {
	var says bytes.Buffer
	err := Pipe(context.Background(), []string{"-relay-pipe"}, strings.NewReader(""), io.Discard, &says)
	if err == nil || !strings.Contains(err.Error(), "#XXXX-XXXX") {
		t.Fatalf("got %v", err)
	}
}

// Given a name in place of a link, the pipe carries what the kakel
// found by that name says, and what it is sent, both ways.
func TestAPipeTakesAKakelByName(t *testing.T) {
	near, far := net.Pipe()
	heard := make(chan string, 1)
	go func() {
		buf := make([]byte, 5)
		_, _ = io.ReadFull(far, buf)
		heard <- string(buf)
		_, _ = far.Write([]byte("hi there"))
		_ = far.Close()
	}()
	asked := ""
	byName := func(_ context.Context, name string, _ Dialer) (net.Conn, error) {
		asked = name
		return near, nil
	}
	in, feed := io.Pipe()
	defer feed.Close()
	go func() { _, _ = feed.Write([]byte("hello")) }()
	var out bytes.Buffer
	err := PipeTo(context.Background(), []string{"-relay-pipe", "-proxy", "none", "nas"}, in, &out, io.Discard, byName)
	if err != nil || asked != "nas" || out.String() != "hi there" || <-heard != "hello" {
		t.Fatalf("asked for %q, carried back %q, %v", asked, out.String(), err)
	}
	// A name nobody goes by says so.
	none := func(context.Context, string, Dialer) (net.Conn, error) {
		return nil, errors.New("no kakel is called \"x\"")
	}
	if err := PipeTo(context.Background(), []string{"-relay-pipe", "x"}, strings.NewReader(""), io.Discard, io.Discard, none); err == nil ||
		!strings.Contains(err.Error(), "no kakel is called") {
		t.Fatalf("an unknown name: %v", err)
	}
}
