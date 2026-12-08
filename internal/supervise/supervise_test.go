package supervise

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// firstBackoffs are the waits before the restart after the 1st to 4th consecutive failure.
var firstBackoffs = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

func TestRun_CancelledCtx_ReturnsNilAndStartsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRunner{}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := Run(ctx, r)

		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
		if got := r.starts(); got != 0 {
			t.Errorf("starts = %d, want 0", got)
		}
	})
}

func TestRun_LiveCtx_StartsOnceAtZeroAndKeepsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &fakeRunner{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		run := goRun(ctx, r)

		// Wait does not advance the bubble clock, so this is t=0.
		synctest.Wait()
		if got := r.starts(); got != 1 {
			t.Errorf("starts at t=0 = %d, want 1", got)
		}
		<-time.After(10 * time.Minute)
		if ok, err := run.returned(); ok {
			t.Errorf("Run returned %v while the child runs, want it to keep waiting", err)
		}
		if got := r.starts(); got != 1 {
			t.Errorf("starts after 10 min = %d, want 1", got)
		}
	})
}

// startWithChild runs Run with c as the first child and waits until the child is up at t=0.
func startWithChild(t *testing.T, c *fakeChild) (context.CancelFunc, running) {
	ctx, cancel := context.WithCancel(t.Context())
	run := goRun(ctx, &fakeRunner{next: []*fakeChild{c}})
	synctest.Wait()
	return cancel, run
}

func TestRun_CancelWhileChildRuns_TerminatesAndReturnsNilOnceItExits(t *testing.T) {
	for _, tc := range []struct {
		name         string
		exitErr      error // what the child exits with on Terminate
		terminateErr error
	}{
		{"exit error is not reported", errors.New("signal: terminated"), nil},
		{"Terminate returns an error while the child exits on it", nil, errors.New("os: process already finished")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := &fakeChild{exit: make(chan error, 1), exitErr: tc.exitErr, terminateErr: tc.terminateErr}
				cancel, run := startWithChild(t, c)

				cancel()

				// No time has passed, so this is within 3 s.
				ok, err := run.returned()
				if !ok || err != nil {
					t.Errorf("Run returned = %v, err = %v; want true, nil", ok, err)
				}
				if terminated, killed := c.state(); !terminated || killed {
					t.Errorf("terminated %v, killed %v; want terminated, not killed", terminated, killed)
				}
			})
		})
	}
}

func TestRun_CancelWhileChildIgnoresTerminate_KillsAtExactly3sThenWaitsForTheExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &fakeChild{exit: make(chan error, 1), ignoreTerminate: true}
		cancel, run := startWithChild(t, c)

		cancel()

		<-time.After(3*time.Second - time.Nanosecond)
		if ok, err := run.returned(); ok {
			t.Errorf("Run returned %v at 3 s - 1 ns, want it to keep waiting", err)
		}
		if terminated, killed := c.state(); !terminated || killed {
			t.Errorf("at 3 s - 1 ns: terminated %v, killed %v; want terminated, not killed", terminated, killed)
		}
		<-time.After(time.Nanosecond)
		if ok, err := run.returned(); ok {
			t.Errorf("Run returned %v after Kill before the child exited, want it to wait", err)
		}
		if terminated, killed := c.state(); !terminated || !killed {
			t.Errorf("at 3 s: terminated %v, killed %v; want terminated and killed", terminated, killed)
		}
		c.finish(errors.New("signal: killed"))
		if ok, err := run.returned(); !ok || err != nil {
			t.Errorf("after the exit: Run returned = %v, err = %v; want true, nil", ok, err)
		}
	})
}

func TestRun_CancelWhileChildIgnoresTerminateAndKillFails_ReturnsTheKillError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &fakeChild{exit: make(chan error, 1), ignoreTerminate: true, killErr: errors.New("no such process")}
		cancel, run := startWithChild(t, c)
		defer c.finish(nil)

		cancel()
		<-time.After(3 * time.Second)

		ok, err := run.returned()
		if !ok || err == nil || err.Error() != "kill filter: no such process" {
			t.Errorf("Run returned = %v, err = %v; want true, \"kill filter: no such process\"", ok, err)
		}
	})
}

func TestBackoff_FailureCount_DoublesFrom1sCappedAt30s(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want time.Duration
	}{
		{1, 1 * time.Second},
		{4, 8 * time.Second},
		{5, 16 * time.Second},
		{6, 30 * time.Second},
		{63, 30 * time.Second},
	} {
		if got := Backoff(tc.n); got != tc.want {
			t.Errorf("Backoff(%d) = %v, want %v", tc.n, got, tc.want)
		}
	}
}

func TestRun_ConsecutiveShortFailures_RestartsAtExactly1s2s4s8s(t *testing.T) {
	for _, tc := range []struct {
		name     string
		startErr error // non-nil: the first 4 starts fail with it
		exitErr  error // otherwise each child exits with it after 10 s
	}{
		{"exit error", nil, errors.New("exit status 1")},
		{"clean exit", nil, nil},
		{"start error", errors.New("pipewire: not found"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				kids := []*fakeChild{newFakeChild(), newFakeChild(), newFakeChild(), newFakeChild(), newFakeChild()}
				r := &fakeRunner{next: kids}
				if tc.startErr != nil {
					r.errs = []error{tc.startErr, tc.startErr, tc.startErr, tc.startErr}
				}
				ctx, cancel := context.WithCancel(t.Context())

				run := goRun(ctx, r)

				for i, delay := range firstBackoffs {
					if tc.startErr == nil {
						<-time.After(10 * time.Second)
						kids[i].finish(tc.exitErr)
					}
					<-time.After(delay - time.Nanosecond)
					synctest.Wait()
					if got := r.starts(); got != i+1 {
						t.Errorf("after failure %d, at %v - 1 ns: starts = %d, want %d", i+1, delay, got, i+1)
						break
					}
					<-time.After(time.Nanosecond)
					synctest.Wait()
					if got := r.starts(); got != i+2 {
						t.Errorf("after failure %d, at exactly %v: starts = %d, want %d", i+1, delay, got, i+2)
						break
					}
				}
				cancel()
				if err := <-run; err != nil {
					t.Errorf("Run after cancel = %v, want nil", err)
				}
			})
		})
	}
}

// failure is one failure of the filter: a start error when startErr is set,
// otherwise a child that exits with exitErr after 10 s.
type failure struct{ startErr, exitErr error }

func TestRun_FiveConsecutiveFailures_ReturnsLastFailureAndStartsNothingMore(t *testing.T) {
	exit1 := failure{exitErr: errors.New("exit status 1")}
	notFound := failure{startErr: errors.New("pipewire: not found")}
	for _, tc := range []struct {
		name     string
		failures [5]failure
		want     string
	}{
		{"exit error", [5]failure{exit1, exit1, exit1, exit1, exit1},
			"filter failed 5 times in a row, last: exit status 1"},
		{"clean exit", [5]failure{},
			"filter failed 5 times in a row, last: exited without error"},
		{"start error", [5]failure{notFound, notFound, notFound, notFound, notFound},
			"filter failed 5 times in a row, last: pipewire: not found"},
		{"both kinds count toward one limit", [5]failure{exit1, notFound, exit1, notFound, {startErr: errors.New("boom")}},
			"filter failed 5 times in a row, last: boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &fakeRunner{}
				var kids [5]*fakeChild // kids[i] is the child of failure i, nil for a start error
				for i, f := range tc.failures {
					r.errs = append(r.errs, f.startErr)
					if f.startErr == nil {
						kids[i] = newFakeChild()
						r.next = append(r.next, kids[i])
					}
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				// fail makes failure i happen: a start error already has, a child exits 10 s after its start.
				fail := func(i int) {
					if kids[i] != nil {
						<-time.After(10 * time.Second)
						kids[i].finish(tc.failures[i].exitErr)
					}
				}

				run := goRun(ctx, r)

				for i, backoff := range firstBackoffs {
					fail(i)
					if ok, err := run.returned(); ok {
						t.Fatalf("after failure %d: Run returned %v, want it to keep going", i+1, err)
					}
					<-time.After(backoff)
					synctest.Wait()
					if got := r.starts(); got != i+2 {
						t.Fatalf("after failure %d and its backoff: starts = %d, want %d", i+1, got, i+2)
					}
				}
				fail(4)

				// No time has passed since the 5th failure.
				ok, err := run.returned()
				if !ok || err == nil || err.Error() != tc.want {
					t.Errorf("at the 5th failure: Run returned = %v, err = %v; want true, %q", ok, err, tc.want)
				}
				if got := r.starts(); got != 5 {
					t.Errorf("at the 5th failure: starts = %d, want 5", got)
				}
				<-time.After(60 * time.Second)
				synctest.Wait()
				if got := r.starts(); got != 5 {
					t.Errorf("60 s after giving up: starts = %d, want 5", got)
				}
			})
		})
	}
}

const failedFiveTimes = "filter failed 5 times in a row, last: exit status 1"

// failFourTimesThenRunFor starts Run with ten children that each exit with "exit status 1":
// the first 4 after 10 s, each restarted after its backoff, the 5th after uptime.
func failFourTimesThenRunFor(t *testing.T, ctx context.Context, uptime time.Duration) (*fakeRunner, []*fakeChild, running) {
	t.Helper()
	exit1 := errors.New("exit status 1")
	var kids []*fakeChild
	for range 10 {
		kids = append(kids, newFakeChild())
	}
	r := &fakeRunner{next: append([]*fakeChild(nil), kids...)}
	run := goRun(ctx, r)
	for i, backoff := range firstBackoffs {
		<-time.After(10 * time.Second)
		kids[i].finish(exit1)
		<-time.After(backoff)
		synctest.Wait()
		if got := r.starts(); got != i+2 {
			t.Fatalf("after short run %d and its backoff: starts = %d, want %d", i+1, got, i+2)
		}
	}
	<-time.After(uptime)
	kids[4].finish(exit1)
	return r, kids, run
}

func TestRun_ChildUp60sMinus1nsAfterFourFailures_IsTheFifthFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		r, _, run := failFourTimesThenRunFor(t, ctx, 60*time.Second-time.Nanosecond)

		// No time has passed since the exit.
		ok, err := run.returned()
		if !ok || err == nil || err.Error() != failedFiveTimes {
			t.Errorf("Run returned = %v, err = %v; want true, %q", ok, err, failedFiveTimes)
		}
		if got := r.starts(); got != 5 {
			t.Errorf("starts = %d, want 5", got)
		}
	})
}

func TestRun_ChildUpExactly60s_ResetsBackoffAndFailureCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exit1 := errors.New("exit status 1")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		r, kids, run := failFourTimesThenRunFor(t, ctx, 60*time.Second)

		if ok, err := run.returned(); ok {
			t.Fatalf("after a healthy run: Run returned %v, want it to keep going", err)
		}
		<-time.After(time.Second - time.Nanosecond)
		synctest.Wait()
		if got := r.starts(); got != 5 {
			t.Errorf("1 s - 1 ns after the healthy run: starts = %d, want 5", got)
		}
		<-time.After(time.Nanosecond)
		synctest.Wait()
		if got := r.starts(); got != 6 {
			t.Fatalf("exactly 1 s after the healthy run: starts = %d, want 6 (backoff reset)", got)
		}
		// 5 more short runs: the count restarts, so the first 4 keep it going and only the 5th gives up.
		for i := 5; i < 9; i++ {
			<-time.After(10 * time.Second)
			kids[i].finish(exit1)
			if ok, err := run.returned(); ok {
				t.Fatalf("after short run %d past the healthy run: Run returned %v, want it to keep going", i-4, err)
			}
			<-time.After(30 * time.Second) // at least any backoff
			synctest.Wait()
			if got := r.starts(); got != i+2 {
				t.Fatalf("after short run %d past the healthy run: starts = %d, want %d", i-4, got, i+2)
			}
		}
		<-time.After(10 * time.Second)
		kids[9].finish(exit1)
		ok, err := run.returned()
		if !ok || err == nil || err.Error() != failedFiveTimes {
			t.Errorf("at the 5th failure after the healthy run: Run returned = %v, err = %v; want true, %q", ok, err, failedFiveTimes)
		}
		if got := r.starts(); got != 10 {
			t.Errorf("at the 5th failure after the healthy run: starts = %d, want 10", got)
		}
	})
}

// cancelHalfwayThroughFirstBackoff cancels 500 ms into the 1 s wait that follows the first failure,
// then checks that Run returns nil at once and starts nothing in the next 30 s.
func cancelHalfwayThroughFirstBackoff(t *testing.T, cancel context.CancelFunc, r *fakeRunner, run running) {
	t.Helper()
	<-time.After(500 * time.Millisecond)
	synctest.Wait()

	cancel()

	// No time has passed since the cancel.
	if ok, err := run.returned(); !ok || err != nil {
		t.Errorf("right after the cancel: Run returned = %v, err = %v; want true, nil", ok, err)
	}
	<-time.After(30 * time.Second)
	synctest.Wait()
	if got := r.starts(); got != 1 {
		t.Errorf("30 s after the cancel: starts = %d, want 1", got)
	}
}

func TestRun_CancelDuringBackoff_ReturnsNilAtOnceAndStartsNothingLater(t *testing.T) {
	t.Run("after a child exit", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			child := newFakeChild()
			r := &fakeRunner{next: []*fakeChild{child}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			run := goRun(ctx, r)
			<-time.After(10 * time.Second)
			child.finish(errors.New("exit status 1"))

			cancelHalfwayThroughFirstBackoff(t, cancel, r, run)

			if terminated, _ := child.state(); terminated {
				t.Errorf("the exited child got Terminate, want nothing sent to it")
			}
		})
	})
	t.Run("after a start error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := &fakeRunner{errs: []error{errors.New("pipewire: not found")}}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			run := goRun(ctx, r)

			cancelHalfwayThroughFirstBackoff(t, cancel, r, run)
		})
	})
}
