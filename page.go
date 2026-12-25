package main

// The page with the status and the pause button. It is only there for this computer, and only with the secret in its address:
// other websites in your browser, and other users of this computer, cannot read it or press anything on it.

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

//go:embed page.html
var page []byte

const pageAddress = "127.0.0.1:47826"

// order is what a button on the page sends.
type order struct {
	Code string
	On   bool
}

func servePage(r *Relay, quit func(), open bool) (already bool, err error) {
	secret := r.config.Page
	listener, err := net.Listen("tcp", pageAddress)
	if err != nil {
		if isOurs(secret) {
			if open {
				browse("http://" + pageAddress + "/#" + secret)
			}
			return true, nil
		}
		if listener, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return false, err
		}
	}
	host := listener.Addr().String()
	server := &http.Server{Handler: pageHandler(r, host, secret, quit), ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	link := "http://" + host + "/#" + secret
	log.Print("The page of this relay: " + link)
	if open {
		browse(link)
	}
	return false, nil
}

func isOurs(secret string) bool {
	request, _ := http.NewRequest("GET", "http://"+pageAddress+"/api/status", nil)
	request.Header.Set("X-Secret", secret)
	response, err := (&http.Client{Timeout: 2 * time.Second}).Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == 200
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
		"forget": func(order) error {
			return r.forget()
		},
		"startup": func(b order) error {
			return startWithComputer(b.On)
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
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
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
		if subtle.ConstantTimeCompare([]byte(q.Header.Get("X-Secret")), []byte(secret)) != 1 {
			http.Error(w, "Not allowed.", 403)
			return
		}
		if q.URL.Path == "/api/status" && q.Method == "GET" {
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
