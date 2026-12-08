package supervise

import (
	"context"
	"fmt"
	"sync"
	"testing/synctest"
)

// fakeChild is a running filter process. By default it exits when it receives Terminate.
// Build it inside the synctest bubble: a channel made outside it is not durably blocking, so synctest.Wait would hang.
type fakeChild struct {
	mu         sync.Mutex
	exit       chan error
	terminated bool
	killed     bool

	ignoreTerminate bool  // keeps running after Terminate, as a hung process does
	exitErr         error // what Wait reports when the child exits on Terminate
	terminateErr    error
	killErr         error
}

func newFakeChild() *fakeChild { return &fakeChild{exit: make(chan error, 1)} }

func (c *fakeChild) Wait() error { return <-c.exit }

func (c *fakeChild) Terminate() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.terminated && !c.ignoreTerminate {
		select { // a child that has already exited stays exited
		case c.exit <- c.exitErr:
		default:
		}
	}
	c.terminated = true
	return c.terminateErr
}

// Kill is recorded but does not end the child: the test reports the exit with finish.
func (c *fakeChild) Kill() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.killed = true
	return c.killErr
}

// finish makes the child report its exit with err, unless it has already exited.
func (c *fakeChild) finish(err error) {
	select {
	case c.exit <- err:
	default:
	}
}

// state reports whether the child has received Terminate and Kill.
func (c *fakeChild) state() (terminated, killed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.terminated, c.killed
}

// fakeRunner fails the first len(errs) starts with those errors (nil entries start normally),
// then starts the children in next first, then new fakeChildren.
type fakeRunner struct {
	mu       sync.Mutex
	errs     []error
	next     []*fakeChild
	attempts int
}

func (r *fakeRunner) Start() (Child, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attempts++
	if len(r.errs) > 0 {
		err := r.errs[0]
		r.errs = r.errs[1:]
		if err != nil {
			return nil, err
		}
	}
	c := newFakeChild()
	if len(r.next) > 0 {
		c, r.next = r.next[0], r.next[1:]
	}
	return c, nil
}

func (r *fakeRunner) starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attempts
}

// running is Run in its own goroutine; its single value is what Run returned.
type running chan error

// goRun starts Run in its own goroutine inside the bubble.
// A panic in Run becomes its result, so it fails the test instead of crashing the binary.
func goRun(ctx context.Context, r Runner) running {
	done := make(running, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("Run panicked: %v", p)
			}
		}()
		done <- Run(ctx, r)
	}()
	return done
}

// returned waits until the bubble is idle, then reports whether Run has returned, and with what.
// It consumes the result: once it reports true, do not wait on the channel again.
func (run running) returned() (bool, error) {
	synctest.Wait()
	select {
	case err := <-run:
		return true, err
	default:
		return false, nil
	}
}
