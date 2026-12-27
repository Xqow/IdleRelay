//go:build !windows && !darwin

package main

// Linux has no tray and no web view that every desktop comes with, so the window is a page in the browser there.

import (
	"context"
	"log"
)

var hasTray = false

var pageLink string

// windowShown: nobody can tell whether a browser has the page open.
func windowShown() bool { return false }

func runWindow(ctx context.Context, _ *Relay, link string, _ func(), background, _ bool) {
	pageLink = link
	log.Print("IdleRelay is here: " + link)
	if !background {
		browse(link)
	}
	<-ctx.Done()
}

func showWindow() {
	if pageLink != "" {
		browse(pageLink)
	}
}
func hideWindow()           {}
func complain(string)       {}
func letOthersComeForward() {}
