package main

// What the window shows. It is a page that is only there for this computer, and only with the secret in its address:
// other websites in your browser, and other users of this computer, cannot read it or press anything on it.

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var page []byte

//go:embed assets/*.woff2 assets/icon.svg
var assets embed.FS

const pageAddress = "127.0.0.1:47826"

// order is what a button on the page sends.
type order struct {
	Code  string
	Key   int64
	On    bool
	Delay *int
	View  string
}

// servePage returns the address of the page. already: IdleRelay runs, and was asked to show its window.
func servePage(r *Relay, quit func(), open bool) (link string, already bool, stop func(), err error) {
	secret := r.config.Page
	listener, err := net.Listen("tcp", pageAddress)
	if err != nil {
		if askOther(secret, open) {
			return "", true, nil, nil
		}
		if listener, err = listenAgain(); err != nil {
			return "", false, nil, err
		}
	}
	host := listener.Addr().String()
	server := &http.Server{Handler: pageHandler(r, host, secret, quit), ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	return "http://" + host + "/#" + secret, false, func() { server.Close() }, nil
}

// askOther finds out whether the program on our address is IdleRelay of this user, and lets it show its window.
// Another version makes room instead: whoever starts a new version wants that one, and two of them would push each other out.
func askOther(secret string, open bool) bool {
	ask := func(method, what string) (version string, ok bool) {
		request, _ := http.NewRequest(method, "http://"+pageAddress+"/api/"+what, strings.NewReader("{}"))
		request.Header.Set("X-Secret", secret)
		response, err := (&http.Client{Timeout: 3 * time.Second}).Do(request)
		if err != nil {
			return "", false
		}
		defer response.Body.Close()
		var s struct{ Version string }
		json.NewDecoder(response.Body).Decode(&s)
		return s.Version, response.StatusCode == 200
	}
	other, ours := ask("GET", "status")
	if !ours || !open {
		return ours
	}
	if other == version {
		letOthersComeForward()
		ask("POST", "open")
		return true
	}
	ask("POST", "quit")
	return false
}

// listenAgain waits until the other version is gone. When something else is there, any other port will do.
func listenAgain() (net.Listener, error) {
	for range 25 {
		if l, err := net.Listen("tcp", pageAddress); err == nil {
			return l, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

func pageHandler(r *Relay, host, secret string, quit func()) http.Handler {
	answer := func(w http.ResponseWriter, code int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(value)
	}
	acts := map[string]func(order) error{
		"pair": func(b order) error {
			return r.pair(b.Code)
		},
		"pause": func(b order) error {
			return r.pause(b.On)
		},
		"forget": func(b order) error {
			return r.forget(b.Key)
		},
		"startup": func(b order) error {
			return startWithComputer(b.On)
		},
		"open": func(order) error { // a second start of the program
			showWindow()
			return nil
		},
		"tray": func(order) error {
			hideWindow()
			return nil
		},
		"site": func(order) error {
			browse(strings.TrimRight(r.config.Site, "/") + "/accounts")
			return nil
		},
		"install": func(order) error {
			program, err := install()
			if err != nil {
				return err
			}
			if !sameFile(program, self) {
				r.restartInto(handover{program: program, shown: true, updated: true})
			}
			return nil
		},
		"uninstall": func(order) error {
			r.mu.Lock()
			r.removed = true
			keys := []int64{}
			for _, k := range r.links {
				keys = append(keys, k.key)
			}
			r.mu.Unlock()
			for _, key := range keys {
				r.forget(key)
			}
			time.AfterFunc(1500*time.Millisecond, quit) // the website hears of it first
			return nil
		},
		"check": func(order) error {
			return r.check(context.Background(), false)
		},
		"update": func(order) error {
			return r.applyUpdate(context.Background())
		},
		"auto": func(b order) error {
			r.mu.Lock()
			r.config.NoUpdates = !b.On
			r.touch()
			err := r.config.save()
			r.mu.Unlock()
			r.wakeAuto()
			return err
		},
		"local": func(b order) error {
			return r.setLocal(b.On, b.Delay)
		},
		"view": func(b order) error {
			if b.View != "" && b.View != "main" && b.View != "updates" {
				return nil
			}
			r.mu.Lock()
			r.view = b.View
			r.touch()
			r.mu.Unlock()
			return nil
		},
		"quit": func(order) error {
			time.AfterFunc(300*time.Millisecond, quit)
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		// A website that points its own name at this computer still sends that name.
		if q.Host != host {
			http.Error(w, "Not found.", 404)
			return
		}
		if q.URL.Path == "/" && q.Method == "GET" {
			h.Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
			return
		}
		if file, ok := strings.CutPrefix(q.URL.Path, "/assets/"); ok && q.Method == "GET" {
			http.ServeFileFS(w, q, assets, "assets/"+file)
			return
		}
		if subtle.ConstantTimeCompare([]byte(q.Header.Get("X-Secret")), []byte(secret)) != 1 {
			http.Error(w, "Not allowed.", 403)
			return
		}
		if q.URL.Path == "/api/status" && q.Method == "GET" {
			if after, err := strconv.ParseInt(q.URL.Query().Get("after"), 10, 64); err == nil { // answered as soon as something is new
				r.wait(q.Context(), after, 25*time.Second)
			}
			answer(w, 200, r.status())
			return
		}
		act := acts[strings.TrimPrefix(q.URL.Path, "/api/")]
		if act == nil || q.Method != "POST" {
			http.Error(w, "Not found.", 404)
			return
		}
		var body order
		json.NewDecoder(http.MaxBytesReader(w, q.Body, 4096)).Decode(&body)
		if err := act(body); err != nil {
			answer(w, 400, map[string]string{"error": err.Error()})
			return
		}
		answer(w, 200, r.status())
	})
}

func browse(link string) {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", link)
	case "darwin":
		command = exec.Command("open", link)
	default:
		command = exec.Command("xdg-open", link)
	}
	if command.Start() == nil {
		go command.Wait()
	}
}
