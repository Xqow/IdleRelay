package main

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestPageIsOnlyForThisComputer(t *testing.T) {
	r := newRelay(&Config{Page: "secret", Connections: []*Connection{{Token: "t"}}, file: filepath.Join(t.TempDir(), "config.json")})
	h := pageHandler(r, "127.0.0.1:47826", "secret", func() {})
	ask := func(method, path, host, secret string) int {
		q := httptest.NewRequest(method, path, strings.NewReader(`{"on":true}`))
		q.Host = host
		if secret != "" {
			q.Header.Set("X-Secret", secret)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		return w.Code
	}
	for _, c := range []struct {
		method, path, host, secret string
		code                       int
	}{
		{"GET", "/", "127.0.0.1:47826", "", 200}, {"GET", "/", "evil.example:47826", "", 404}, {"GET", "/assets/icon.svg", "127.0.0.1:47826", "", 200}, {"GET", "/assets/../main.go", "127.0.0.1:47826", "", 400}, {"POST", "/api/quit", "127.0.0.1:47826", "", 403}, {"GET", "/api/status", "evil.example:47826", "secret", 404},
		{"GET", "/api/status", "127.0.0.1:47826", "", 403}, {"GET", "/api/status", "127.0.0.1:47826", "wrong", 403}, {"GET", "/api/status", "127.0.0.1:47826", "secret", 200},
		{"POST", "/api/pause", "127.0.0.1:47826", "", 403}, {"GET", "/api/pause", "127.0.0.1:47826", "secret", 404}, {"POST", "/api/nothing", "127.0.0.1:47826", "secret", 404},
	} {
		if got := ask(c.method, c.path, c.host, c.secret); got != c.code {
			t.Errorf("%v: %d", c, got)
		}
	}
	if s, _ := json.Marshal(r.status()); strings.Contains(string(s), `"events":null`) || strings.Contains(string(s), `"streams":null`) {
		t.Error("the page needs lists, also empty ones", string(s))
	}
	if r.config.Paused {
		t.Fatal("somebody else could pause it")
	}
	if ask("POST", "/api/pause", "127.0.0.1:47826", "secret") != 200 || !r.config.Paused {
		t.Fatal("pause does not work")
	}
	if again, err := loadConfig(filepath.Dir(r.config.file)); err != nil || !again.Paused || len(again.Connections) != 1 || again.Connections[0].Token != "t" {
		t.Fatal("a pause has to stay after a restart", err)
	}
}
