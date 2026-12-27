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
// void setMenu(const char *text, int kind, int paused, int ready);
// void showProblem(const char *text);
import "C"

import (
	"context"
	"fmt"
	"time"
	"unsafe"
)

var hasTray = true

var theRelay *Relay
var theQuit func()

func runWindow(ctx context.Context, relay *Relay, link string, quit func(), background bool) {
	theRelay, theQuit = relay, quit
	inWindow.Store(true)
	context.AfterFunc(ctx, func() { C.stopApp() })
	go func() {
		for ctx.Err() == nil {
			updateMenu()
			time.Sleep(time.Second)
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
	s := theRelay.status()
	kind, text, paused, ready := 0, "", C.int(0), C.int(1)
	switch {
	case s.State == "new" || s.State == "refused":
		kind, text, ready = 1, "Not connected yet", 0
	case s.Paused:
		kind, text, paused = 2, "Paused", 1
	case s.State != "on":
		kind, text = 1, "Connecting ..."
	default:
		text = fmt.Sprintf("Connected, %d open right now", len(s.Streams))
	}
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.setMenu(c, C.int(kind), paused, ready)
}

//export menuPaused
func menuPaused() { go func() { theRelay.pause(!theRelay.status().Paused); updateMenu() }() }

//export menuQuits
func menuQuits() { theQuit() }

func showWindow()           { C.openWindow() }
func hideWindow()           { C.closeWindow() }
func letOthersComeForward() {}
func complain(text string) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.showProblem(c)
}
