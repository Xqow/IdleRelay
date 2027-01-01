package main

// When updates are looked for and when they take over. The update page shows each step.
// Auto-update is lightweight: periodic checks and release hints, no busy timers, and when
// turned off no automatic checks run at all.

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// handover is the program that takes over when this one has ended.
type handover struct {
	program string
	shown   bool // it opens its window
	updated bool
}

// update is what the window shows about updates. Guarded by Relay.mu.
// State is "", "checking", "upToDate", "available", "updating", "ready", or "failed".
type update struct {
	State     string `json:"state"`
	Newer     string `json:"newer"` // a version that is there and does not run yet
	Ready     bool   `json:"ready"` // it is in place and takes over with a restart
	Busy      bool   `json:"busy"`
	Note      string `json:"note"`
	CheckedAt int64  `json:"checkedAt,omitempty"`
	since     time.Time
}

// restartInto ends this program and starts another one in its place.
func (r *Relay) restartInto(next handover) {
	r.mu.Lock()
	r.after = &next
	quit := r.quit
	r.mu.Unlock()
	time.AfterFunc(300*time.Millisecond, quit) // the page gets its answer first
}

// wakeAuto nudges the background updater when the user toggles auto-update.
func (r *Relay) wakeAuto() {
	select {
	case r.autoWake <- struct{}{}:
	default:
	}
}

// A release hint only advances the next GitHub check. Never accept a download
// location from the site. Multiple users of one computer share this limit.
func (r *Relay) releaseHint(v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.config.NoUpdates || r.update.Ready || !newer(v, version) || time.Since(r.lastHint) < retryCheck {
		return
	}
	r.lastHint = time.Now()
	r.wakeAuto()
}

// check looks for a newer version on GitHub.
// downloadNow: also download and prepare it immediately (used by auto-update or when the user clicks Update).
func (r *Relay) check(ctx context.Context, downloadNow bool) error {
	if !released(version) {
		r.mu.Lock()
		r.update.State = "failed"
		r.update.Note = "This is a build of your own, which does not update."
		r.update.CheckedAt = time.Now().UnixMilli()
		r.touch()
		r.mu.Unlock()
		return errors.New("This is a build of your own, which does not update.")
	}
	r.mu.Lock()
	if r.update.Busy || r.update.Ready {
		r.mu.Unlock()
		return nil
	}
	r.update.State = "checking"
	r.update.Busy = true
	r.update.Note = ""
	r.touch()
	r.mu.Unlock()

	v, err := latest(ctx)
	there := err == nil && newer(v, version)
	if there && downloadNow {
		r.mu.Lock()
		r.update.State = "updating"
		r.update.Newer = v
		r.touch()
		r.mu.Unlock()
		err = download(ctx, v)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.touch()
	r.update.Busy = false
	r.update.CheckedAt = time.Now().UnixMilli()
	switch {
	case err != nil:
		r.noted("Looking for an update failed: %v", err)
		r.update.State = "failed"
		r.update.Note = "The update did not work. Try again later."
		return errors.New(r.update.Note)
	case !there:
		r.update.State = "upToDate"
		r.update.Newer = ""
		r.update.Note = "You are on the newest version."
	case downloadNow:
		r.update.State = "ready"
		r.update.Newer = v
		r.update.Ready = true
		r.update.Note = ""
		r.update.since = time.Now()
		r.noted("Version %s is downloaded.", v)
	default:
		r.update.State = "available"
		r.update.Newer = v
		r.update.Note = ""
	}
	return nil
}

// applyUpdate downloads an available update (if needed) and restarts into it.
func (r *Relay) applyUpdate(ctx context.Context) error {
	r.mu.Lock()
	ready := r.update.Ready
	r.mu.Unlock()
	if !ready {
		if err := r.check(ctx, true); err != nil {
			return err
		}
	}
	r.mu.Lock()
	ready = r.update.Ready
	r.mu.Unlock()
	if ready {
		r.restartInto(handover{program: self, shown: true, updated: true})
	}
	return nil
}

// quiet: a restart now takes nobody out of a game.
func (r *Relay) quiet() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.config.Paused || len(r.streams)+r.pending == 0
}

// updates runs automatic checks only while AutoUpdate is enabled.
// When AutoUpdate is off, no timers run and no automatic checks happen.
func (r *Relay) updates(ctx context.Context, shown func() bool) {
	if !released(version) {
		return
	}
	nextWait := firstCheck
	failures := 0
	for {
		r.mu.Lock()
		auto, ready, since := !r.config.NoUpdates, r.update.Ready, r.update.since
		r.mu.Unlock()

		if !auto {
			// Auto-update is off: zero timers, zero automatic checks. Wait until toggled on or exit.
			select {
			case <-ctx.Done():
				return
			case <-r.autoWake:
				nextWait = firstCheck
				continue
			}
		}

		if ready {
			// An open window means somebody is looking at it: then only the button restarts.
			if r.quiet() && !shown() || time.Since(since) > mostWait {
				r.restartInto(handover{program: self, shown: shown(), updated: true})
				return
			}
			t := time.NewTimer(time.Minute)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-r.autoWake:
				t.Stop()
			case <-t.C:
			}
			continue
		}

		t := time.NewTimer(nextWait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-r.autoWake:
			t.Stop()
			nextWait = rand.N(30 * time.Second)
			continue
		case <-t.C:
		}

		r.mu.Lock()
		stillAuto := !r.config.NoUpdates
		r.mu.Unlock()
		if !stillAuto {
			continue
		}
		err := r.check(ctx, true)
		r.mu.Lock()
		pending := r.update.Busy || r.update.State == "available"
		r.mu.Unlock()
		if err != nil || pending {
			nextWait = min(nextCheck, retryCheck<<failures)
			failures = min(4, failures+1)
		} else {
			failures = 0
			nextWait = nextCheck
		}
	}
}
