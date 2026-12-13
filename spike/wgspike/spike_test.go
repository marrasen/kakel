package main

import (
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

// TestSpike runs the server and a Go WireGuard client on loopback, and the
// client fetches the page, /5mb, spike.kakel and a forward target.
func TestSpike(t *testing.T) {
	lan, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lan.Close()
	go http.Serve(lan, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello from the LAN target")
	}))

	u, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := u.LocalAddr().(*net.UDPAddr).Port
	u.Close()

	dir := t.TempDir()
	c := config{port: port, dir: dir, endpoint: fmt.Sprintf("127.0.0.1:%d", port), upstream: systemResolver()}
	if err := c.forwards.Set("10.98.99.2:80=" + lan.Addr().String()); err != nil {
		t.Fatal(err)
	}
	s, err := start(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()

	if err := runCheck(filepath.Join(dir, "client.conf"), "10.98.99.2:80", t.Logf); err != nil {
		t.Fatal(err)
	}
	if s.queries.Load() == 0 {
		t.Fatal("server saw no DNS queries")
	}
	t.Logf("server saw %d DNS queries", s.queries.Load())

	// Keys survive a restart: the same config comes back.
	s.close()
	s2, err := start(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.close()
	if s2.conf != s.conf {
		t.Fatal("config changed across a restart")
	}
}
