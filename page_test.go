package main

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestPageIsOnlyForThisComputer(t *testing.T) {
	r := newRelay(&Config{Page: "secret", Token: "t", file: filepath.Join(t.TempDir(), "config.json")})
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
		{"GET", "/", "127.0.0.1:47826", "", 200}, {"GET", "/", "evil.example:47826", "", 404}, {"GET", "/api/status", "evil.example:47826", "secret", 404},
		{"GET", "/api/status", "127.0.0.1:47826", "", 403}, {"GET", "/api/status", "127.0.0.1:47826", "wrong", 403}, {"GET", "/api/status", "127.0.0.1:47826", "secret", 200},
		{"POST", "/api/pause", "127.0.0.1:47826", "", 403}, {"GET", "/api/pause", "127.0.0.1:47826", "secret", 404}, {"POST", "/api/nothing", "127.0.0.1:47826", "secret", 404},
	} {
		if got := ask(c.method, c.path, c.host, c.secret); got != c.code {
			t.Errorf("%v: %d", c, got)
		}
	}
	if r.config.Paused {
		t.Fatal("somebody else could pause it")
	}
	if ask("POST", "/api/pause", "127.0.0.1:47826", "secret") != 200 || !r.config.Paused {
		t.Fatal("pause does not work")
	}
	if again, err := loadConfig(filepath.Dir(r.config.file)); err != nil || !again.Paused || again.Token != "t" {
		t.Fatal("a pause has to stay after a restart", err)
	}
}
