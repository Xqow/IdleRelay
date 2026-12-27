package main

// When updates are looked for and when they take over. The window shows each step.

import (
	"context"
	"errors"
	"time"
)

// handover is the program that takes over when this one has ended.
type handover struct {
	program string
	shown   bool // it opens its window
	updated bool
}

// update is what the window shows about updates. Guarded by Relay.mu.
type update struct {
	Newer string `json:"newer"` // a version that is there and does not run yet
	Ready bool   `json:"ready"` // it is in place and takes over with a restart
	Busy  bool   `json:"busy"`
	Note  string `json:"note"`
	since time.Time
}

// restartInto ends this program and starts another one in its place.
func (r *Relay) restartInto(next handover) {
	r.mu.Lock()
	r.after = &next
	quit := r.quit
	r.mu.Unlock()
	time.AfterFunc(300*time.Millisecond, quit) // the page gets its answer first
}

// check looks for a newer version and gets it. asked: somebody pressed the button, so it does not matter whether updates are on.
func (r *Relay) check(ctx context.Context, asked bool) error {
	if !released(version) {
		return errors.New("This is a build of your own, which does not update.")
	}
	r.mu.Lock()
	if r.update.Busy || r.update.Ready {
		r.mu.Unlock()
		return nil
	}
	r.update.Busy, r.update.Note = true, ""
	auto := !r.config.NoUpdates
	r.touch()
	r.mu.Unlock()
	v, err := latest(ctx)
	there := err == nil && newer(v, version)
	if there && (auto || asked) {
		r.mu.Lock()
		r.update.Newer = v
		r.touch()
		r.mu.Unlock()
		err = download(ctx, v)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	defer r.touch()
	r.update.Busy = false
	switch {
	case err != nil:
		r.noted("Looking for an update failed: %v", err)
		r.update.Note = "The update did not work. It is tried again later."
		return errors.New(r.update.Note)
	case !there:
		r.update.Note = "This is the newest version."
	case auto || asked:
		r.update.Newer, r.update.Ready, r.update.since = v, true, time.Now()
		r.noted("Version %s is downloaded.", v)
	default:
		r.update.Newer = v
	}
	return nil
}

// quiet: a restart now takes nobody out of a game.
func (r *Relay) quiet() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.config.Paused || len(r.streams)+r.pending == 0
}

// updates looks now and then, and lets a new version take over at a good moment. shown says whether the window is open.
func (r *Relay) updates(ctx context.Context, shown func() bool) {
	if !released(version) {
		return
	}
	look := time.NewTimer(firstCheck)
	defer look.Stop()
	every := time.NewTicker(time.Minute)
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
			r.check(ctx, false)
			look.Reset(nextCheck)
		case <-every.C:
		}
		r.mu.Lock()
		ready, since, auto := r.update.Ready, r.update.since, !r.config.NoUpdates
		r.mu.Unlock()
		// An open window means somebody is looking at it: then only the button restarts.
		if ready && auto && (r.quiet() && !shown() || time.Since(since) > mostWait) {
			r.restartInto(handover{program: self, shown: shown(), updated: true})
			return
		}
	}
}
