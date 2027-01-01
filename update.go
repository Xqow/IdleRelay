package main

// Updates come from the releases of this program on GitHub, and from nowhere else. The new file is checked against the checksums of
// the release and started once, then it takes the place of the old one. It takes over when nothing is open, or after a day at most.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var releases = "https://github.com/Xqow/IdleRelay/releases" // -updates changes it, for tryouts

const (
	firstCheck = 15 * time.Second
	nextCheck  = 30 * time.Minute
	retryCheck = 2 * time.Minute
	mostWait   = 24 * time.Hour
	largest    = 100 << 20
)

// numbers of a version like 2.3.0. A build of your own has none, and is never updated.
func numbers(v string) (n [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

func released(v string) bool {
	n, ok := numbers(v)
	return ok && n != [3]int{}
}

func newer(than, v string) bool {
	a, x := numbers(than)
	b, y := numbers(v)
	if !x || !y {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

// asset is the file of a release for this computer.
func asset() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "windows/amd64":
		return "idle-relay-windows.exe"
	case "darwin/amd64", "darwin/arm64":
		return "idle-relay-mac.zip"
	case "linux/amd64":
		return "idle-relay-linux"
	case "linux/arm64":
		return "idle-relay-pi"
	case "linux/arm":
		return "idle-relay-pi-32bit"
	}
	return ""
}

// latest is the newest version. The address of the newest release leads to it, which GitHub answers as often as anybody likes.
func latest(ctx context.Context) (string, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	client := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	response.Body.Close()
	_, v, ok := strings.Cut(response.Header.Get("Location"), "/tag/v")
	if !ok || !released(v) {
		return "", errors.New("no release found")
	}
	return v, nil
}

func fetch(ctx context.Context, address string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	// Never from an encrypted address to an open one.
	client := http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(next *http.Request, before []*http.Request) error {
		if len(before) > 5 || before[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return errors.New("the download was sent somewhere unsafe")
		}
		return nil
	}}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, errors.New("the download answered " + response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, largest+1))
	if len(data) > largest {
		return nil, errors.New("the download is far too large")
	}
	return data, err
}

// matches looks the file up in SHA256SUMS.
func matches(data []byte, sums, name string) bool {
	sum := sha256.Sum256(data)
	for line := range strings.Lines(sums) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			return f[0] == hex.EncodeToString(sum[:])
		}
	}
	return false
}

// hidden is a name next to a file, for its new and its old version.
func hidden(path, what string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+what)
}

// swap puts fresh where target is. A program that runs cannot be written over, but it can be moved away.
func swap(fresh, target string) error {
	old := hidden(target, "old")
	os.RemoveAll(old)
	had := true
	if err := os.Rename(target, old); os.IsNotExist(err) {
		had = false
	} else if err != nil {
		return err
	}
	if err := os.Rename(fresh, target); err != nil {
		if had {
			os.Rename(old, target)
		}
		return err
	}
	return nil
}

// tidy removes what the last update left behind. The old program may still be ending.
func tidy() {
	app := appPath()
	for range 20 {
		if os.RemoveAll(hidden(app, "old")) == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// download gets a version and puts it in the place of this program. It runs from the next start on.
func download(ctx context.Context, v string) error {
	name := asset()
	if name == "" {
		return errors.New("there is no download for this kind of computer")
	}
	from := releases + "/download/v" + v + "/"
	sums, err := fetch(ctx, from+"SHA256SUMS")
	if err != nil {
		return err
	}
	data, err := fetch(ctx, from+name)
	if err != nil {
		return err
	}
	if !matches(data, string(sums), name) {
		return errors.New("the download does not match its checksum")
	}
	app := appPath()
	fresh := hidden(app, "new")
	os.RemoveAll(fresh)
	defer os.RemoveAll(fresh)
	program := fresh
	if strings.HasSuffix(name, ".zip") {
		if app == self {
			return errors.New("this is not the app")
		}
		zip := fresh + ".zip"
		defer os.Remove(zip)
		if err := os.WriteFile(zip, data, 0o600); err != nil {
			return err
		}
		if err := exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", zip, fresh).Run(); err != nil {
			return err
		}
		inside := filepath.Join(fresh, "IdleRelay.app")
		program = filepath.Join(inside, "Contents/MacOS/IdleRelay")
		if got := versionOf(program); got != v {
			return errors.New("the new version does not start")
		}
		return swap(inside, app)
	}
	if err := os.WriteFile(fresh, data, 0o755); err != nil {
		return err
	}
	if got := versionOf(program); got != v {
		return errors.New("the new version does not start")
	}
	return swap(fresh, app)
}
