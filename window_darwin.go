package main

// The window and the icon in the menu bar on a Mac. The window shows the page from page.go. window_darwin.m has the part in Objective-C.
// The user decides when the window goes away and the program stays: with the button for it, or when the window asks after a click on the red button.

// #cgo CFLAGS: -x objective-c -fobjc-arc
// #cgo LDFLAGS: -framework Cocoa -framework WebKit
// #include <stdlib.h>
// void runApp(const char *link, int background);
// void openWindow(void);
// void closeWindow(void);
// void stopApp(void);
// int windowShows(void);
// void setMenu(const char *text, int kind, int paused, int ready);
// void showProblem(const char *text);
import "C"

import (
	"context"
	"time"
	"unsafe"
)

var hasTray = true

var theRelay *Relay
var theQuit func()

// windowShown: the user can see the window.
func windowShown() bool { return C.windowShows() != 0 }

func runWindow(ctx context.Context, relay *Relay, link string, quit func(), background, _ bool) {
	theRelay, theQuit = relay, quit
	inWindow.Store(true)
	context.AfterFunc(ctx, func() { C.stopApp() })
	go func() {
		for seen := int64(-1); ctx.Err() == nil; {
			seen = relay.wait(ctx, seen, time.Hour)
			updateMenu()
		}
	}()
	text := C.CString(link)
	defer C.free(unsafe.Pointer(text))
	quiet := C.int(0)
	if background {
		quiet = 1
	}
	C.runApp(text, quiet)
}

func updateMenu() {
	icon, text, paused, ready := theRelay.glance()
	kind := map[string]C.int{"wait": 1, "paused": 2}[icon]
	flag := func(b bool) C.int {
		if b {
			return 1
		}
		return 0
	}
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.setMenu(c, kind, flag(paused), flag(ready))
}

//export menuPaused
func menuPaused() { go theRelay.toggle() }

//export menuQuits
func menuQuits() { theQuit() }

// macOS ends the program itself at a shutdown or logout, so this is the last moment.
//
//export macEnds
func macEnds() { theRelay.goodbye() }

//export macSleeps
func macSleeps() { theRelay.sleep() }

//export macWakes
func macWakes() { go theRelay.wake() }

func showWindow()           { C.openWindow() }
func hideWindow()           { C.closeWindow() }
func letOthersComeForward() {}
func complain(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.showProblem(c)
}
