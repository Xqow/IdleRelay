package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestVersions(t *testing.T) {
	if !newer("2.10.0", "2.9.9") || newer("2.3.0", "2.3.0") || newer("2.2.0", "2.3.0") || newer("development", "1.0.0") {
		t.Error("versions are compared wrong")
	}
	if released("development") || released("0.0.0") || !released("2.3.0") {
		t.Error("a build of your own must not update")
	}
}

// A release as GitHub answers it, with a script as the program.
func TestUpdate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the others are tried out on real machines, see tryout")
	}
	program := []byte("#!/bin/sh\necho 9.0.0\n")
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(program), asset())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/latest":
			http.Redirect(w, q, "/tag/v9.0.0", http.StatusFound)
		case "/download/v9.0.0/SHA256SUMS":
			fmt.Fprint(w, sums)
		case "/download/v9.0.0/" + asset():
			w.Write(program)
		default:
			http.NotFound(w, q)
		}
	}))
	defer server.Close()
	was, wasSelf := releases, self
	defer func() { releases, self = was, wasSelf }()
	releases, self = server.URL, filepath.Join(t.TempDir(), "idle-relay")
	os.WriteFile(self, []byte("old"), 0o755)
	v, err := latest(context.Background())
	if err != nil || v != "9.0.0" {
		t.Fatal(v, err)
	}
	good := sums
	sums = fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte("another")), asset())
	if download(context.Background(), v) == nil {
		t.Fatal("a wrong checksum got through")
	}
	if data, _ := os.ReadFile(self); string(data) != "old" {
		t.Fatal("a failed update changed the program")
	}
	sums = good
	if err := download(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(self); string(data) != string(program) {
		t.Fatal("the new program is not in place")
	}
	tidy()
	if left, _ := os.ReadDir(filepath.Dir(self)); len(left) != 1 {
		t.Fatal("left behind", left)
	}
}

func TestReleaseHint(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "2.6.0"
	r := newRelay(&Config{NoUpdates: true})
	r.releaseHint("2.7.0")
	r.config.NoUpdates = false
	r.releaseHint("2.6.0")
	r.releaseHint("2.5.1")
	r.releaseHint("https://example.com")
	if len(r.autoWake) != 0 {
		t.Fatal("ignored hint woke updater")
	}
	r.releaseHint("2.6.1")
	select {
	case <-r.autoWake:
	default:
		t.Fatal("no release check")
	}
	r.releaseHint("2.6.2")
	if len(r.autoWake) != 0 {
		t.Fatal("duplicate check")
	}
}
