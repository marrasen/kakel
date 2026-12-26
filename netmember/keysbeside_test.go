package netmember

import (
	"bytes"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

// The app reads this kakel's keys, to sign in and to reach a hub, while a
// step beside replaces them: each read has the old keys or the new, and
// once the step is over, the new.
func TestKeysAreReadWhileAStepReplacesThem(t *testing.T) {
	laptop, _, _, admin := threeKakels(t)
	rls, err := laptop.Relays()
	if err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			laptop.ClientOf(rls[0]).Close()
			if c, err := laptop.Client(); err == nil {
				c.Close()
			}
			_ = laptop.Fingerprint()
			_, _ = laptop.DeviceSigner()
			_, _ = laptop.HostSigner()
			_ = laptop.KeysNow()
			_ = laptop.KeysKept()
		}
	}()
	before, print := laptop.KeysNow().Device, laptop.Fingerprint()
	took, err := laptop.ReplaceKeys(ctxOf(t), admin, adminKey(t), "new item")
	close(stop)
	<-done
	if !took || err != nil {
		t.Fatalf("the replacement: %v, %v", took, err)
	}
	if bytes.Equal(before, laptop.KeysNow().Device) || laptop.Fingerprint() == print {
		t.Fatal("the keys read after are not the new ones")
	}
}

// Two that take the leftovers at once, as two steps beside each other do,
// are told once between them that the keys were replaced.
func TestLeftoversTakenAtOnceAreHandedOutOnce(t *testing.T) {
	laptop, _, _, admin := threeKakels(t)
	restore := loseReplies(t)
	if took, err := laptop.ReplaceKeys(ctxOf(t), admin, adminKey(t), "new item"); took || !errors.Is(err, ErrUnsure) {
		t.Fatalf("the replacement with its answer lost: %v, %v", took, err)
	}
	restore()
	laptop.FinishKeys(ctxOf(t))
	var wg sync.WaitGroup
	var told atomic.Int32
	for range 2 {
		wg.Go(func() {
			if laptop.TakeLeftovers().KeysReplaced {
				told.Add(1)
			}
		})
	}
	wg.Wait()
	if n := told.Load(); n != 1 {
		t.Fatalf("told %d times that the keys were replaced", n)
	}
}
