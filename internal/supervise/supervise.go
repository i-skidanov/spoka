// Package supervise keeps the filter process running for as long as the context lives.
package supervise

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Child is a running filter process.
type Child interface {
	Wait() error
	Terminate() error
	Kill() error
}

// Runner starts a new filter process.
type Runner interface {
	Start() (Child, error)
}

// maxFailures is how many consecutive failures Run tolerates before giving up.
const maxFailures = 5

// Run keeps the filter running until ctx is cancelled, restarting it Backoff(n) after
// the n-th consecutive failure (1 s after a run of 60 s or more, which resets the count) and giving up at the 5th, then stops it: Terminate, and Kill if it has not exited 3 s later.
func Run(ctx context.Context, r Runner) error {
	for n := 1; ctx.Err() == nil; n++ {
		c, err := r.Start()
		if err == nil {
			up := time.Now()
			exited := make(chan error, 1)
			go func() { exited <- c.Wait() }()
			select {
			case err = <-exited:
			case <-ctx.Done():
				return stop(c, exited)
			}
			if err == nil {
				err = errors.New("exited without error")
			}
			if time.Since(up) >= 60*time.Second {
				n = 0 // a run of 60 s or more is healthy and ends the failure streak
			}
		}
		if n == maxFailures {
			return fmt.Errorf("filter failed %d times in a row, last: %w", maxFailures, err)
		}
		select {
		case <-time.After(Backoff(max(n, 1))):
		case <-ctx.Done(): // the loop condition then returns nil
		}
	}
	return nil
}

// stop ends a running child: Terminate, and Kill if it has not exited 3 s later.
func stop(c Child, exited <-chan error) error {
	c.Terminate()
	grace, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case <-exited:
		return nil
	case <-grace.Done():
	}
	if err := c.Kill(); err != nil {
		return fmt.Errorf("kill filter: %w", err)
	}
	<-exited
	return nil
}

// Backoff is the wait before restart after n consecutive failures:
// 1 s doubling per failure, capped at 30 s.
func Backoff(n int) time.Duration {
	if n > 5 {
		return 30 * time.Second
	}
	return time.Second << (n - 1)
}
