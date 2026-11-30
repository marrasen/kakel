package jobs

import (
	"context"
	"sync"

	"github.com/marrasen/kakel/vfs"
)

// bigFile is the size from which a file is copied on its own, as it already keeps many requests on their way.
const bigFile = 1 << 20

// pool runs work on up to a set number of goroutines and keeps the first failure, which cancels the rest.
type pool struct {
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}
	wg     sync.WaitGroup

	mu  sync.Mutex
	err error
}

// newPool returns a pool that runs n pieces of work at once under ctx.
func newPool(ctx context.Context, n int) *pool {
	ctx, cancel := context.WithCancel(ctx)
	return &pool{ctx: ctx, cancel: cancel, slots: make(chan struct{}, max(n, 1))}
}

// Go runs fn once a slot is free, waiting for one, and returns the pool's failure instead when there is one.
func (p *pool) Go(fn func(ctx context.Context) error) error {
	select {
	case p.slots <- struct{}{}:
	case <-p.ctx.Done():
		return p.failure()
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() { <-p.slots }()
		p.fail(fn(p.ctx))
	}()
	return nil
}

// Spawn runs fn once a slot is free without waiting for one, so work running in the pool can start more.
func (p *pool) Spawn(fn func(ctx context.Context) error) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		select {
		case p.slots <- struct{}{}:
		case <-p.ctx.Done():
			return
		}
		defer func() { <-p.slots }()
		if p.ctx.Err() != nil {
			return
		}
		p.fail(fn(p.ctx))
	}()
}

// Drain waits for the work running now and returns the pool's failure.
func (p *pool) Drain() error {
	p.wg.Wait()
	return p.failure()
}

// Stop waits for what is running, cancelling it first when err is a failure, and returns the first failure.
func (p *pool) Stop(err error) error {
	p.fail(err)
	p.wg.Wait()
	defer p.cancel()
	return p.failure()
}

// fail keeps err when it is the first failure and cancels the rest.
func (p *pool) fail(err error) {
	if err == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		p.err = err
		p.cancel()
	}
}

// failure is the first failure, or why the pool's context ended.
func (p *pool) failure() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	return p.ctx.Err()
}

// spreadFor is how many pieces of work a job runs at once: many when an end of it is over SFTP, where each waits
// on a round trip, and one otherwise.
func spreadFor(ends ...vfs.FS) int {
	far := false
	for _, f := range ends {
		switch f.(type) {
		case *vfs.SFTP:
			far = true
		case *vfs.Local, nil:
		default:
			// Not known to be safe to use from several goroutines at once.
			return 1
		}
	}
	if far {
		return vfs.Spread
	}
	return 1
}
