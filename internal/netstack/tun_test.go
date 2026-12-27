package netstack

import (
	"errors"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"
)

// A tunnel closes while packets are sent through it, with nothing panicking
// and nobody left waiting: in WireGuard's own this ended the program with
// "send on closed channel".
func TestATunnelClosesWhilePacketsAreSent(t *testing.T) {
	for range 300 {
		dev, tnet, err := CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.98.98.2")}, nil, 1280)
		if err != nil {
			t.Fatal(err)
		}
		to := netip.MustParseAddrPort("10.98.99.1:80")
		var senders, readers sync.WaitGroup
		started := make(chan struct{}, 4)
		for range 4 {
			c, err := tnet.DialUDPAddrPort(netip.AddrPort{}, to)
			if err != nil {
				t.Fatal(err)
			}
			senders.Go(func() {
				defer func() { _ = c.Close() }()
				for i := range 200 {
					if i == 1 {
						started <- struct{}{}
					}
					_, _ = c.Write([]byte("x"))
				}
			})
		}
		readers.Go(func() {
			buf := [][]byte{make([]byte, 1500)}
			for {
				if _, err := dev.Read(buf, make([]int, 1), 0); err != nil {
					if !errors.Is(err, os.ErrClosed) {
						t.Errorf("a closed tunnel read: %v", err)
					}
					return
				}
			}
		})
		<-started
		if err := errors.Join(dev.Close(), dev.Close()); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() { senders.Wait(); readers.Wait(); close(ended) }()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Fatal("something still waits on a closed tunnel")
		}
	}
}
