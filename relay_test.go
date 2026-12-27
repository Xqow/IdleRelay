package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// people is a website where every code is also the token and the name of a user.
type people struct {
	mu    sync.Mutex
	gone  map[string]bool
	heard []string
}

func (p *people) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	if q.URL.Path == "/api/relay/pair" {
		var b struct{ Code string }
		json.NewDecoder(q.Body).Decode(&b)
		json.NewEncoder(w).Encode(map[string]string{"id": "id-" + strings.ToLower(b.Code), "token": b.Code, "name": "PC", "user": b.Code})
		return
	}
	who := strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	gone := p.gone[who]
	p.mu.Unlock()
	if gone {
		w.Header().Set("X-Gone", "1")
		w.WriteHeader(403)
		return
	}
	c, rw, _ := w.(http.Hijacker).Hijack()
	defer c.Close()
	fmt.Fprint(c, "HTTP/1.1 101 Switching Protocols\r\n\r\n")
	b, _ := json.Marshal([]any{"hello", map[string]string{"id": "id-" + strings.ToLower(who), "name": "PC", "user": who}})
	c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	size := make([]byte, 4)
	for {
		if _, err := io.ReadFull(rw, size); err != nil {
			return
		}
		body := make([]byte, binary.BigEndian.Uint32(size))
		io.ReadFull(rw, body)
		p.mu.Lock()
		p.heard = append(p.heard, who+" "+string(body))
		p.mu.Unlock()
	}
}

func TestSeveralPeople(t *testing.T) {
	site := &people{gone: map[string]bool{"Old": true}}
	server := httptest.NewServer(site)
	defer server.Close()
	folder := t.TempDir()
	// The file of a version before 2.1, with one connection that still works.
	os.WriteFile(filepath.Join(folder, "config.json"), []byte(`{"site":"`+server.URL+`","token":"Paul","name":"PC","paused":false,"page":"x"}`), 0o600)
	config, err := loadConfig(folder)
	if err != nil || len(config.Connections) != 1 || config.Connections[0].Token != "Paul" {
		t.Fatal("the old connection has to stay", err)
	}
	r := newRelay(config)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go r.run(ctx)
	until := func(what string, check func(s status) bool) {
		t.Helper()
		for range 300 {
			if check(r.status()) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s: %+v", what, r.status())
	}
	names := func(s status) (all string) {
		for _, c := range s.Connections {
			all += c.User + " " + c.State + ","
		}
		return
	}
	heard := func(what string) bool {
		site.mu.Lock()
		defer site.mu.Unlock()
		return strings.Contains(strings.Join(site.heard, "\n"), what)
	}
	until("Paul", func(s status) bool { return names(s) == "Paul on," })
	if err := r.pair("Mia"); err != nil {
		t.Fatal(err)
	}
	until("both", func(s status) bool { return names(s) == "Paul on,Mia on," })
	if err := r.pair("MIA"); err != nil {
		t.Fatal(err)
	}
	until("the same connection again replaces the old one", func(s status) bool { return names(s) == "Paul on,MIA on," })
	r.pause(true)
	until("both hear of the pause", func(status) bool { return heard(`Paul ["paused",true]`) && heard(`MIA ["paused",true]`) })
	r.pause(false)
	r.forget(r.status().Connections[1].Key)
	until("only Paul", func(s status) bool { return names(s) == "Paul on," && heard(`MIA ["forgot"]`) })
	if heard(`Paul ["forgot"]`) {
		t.Fatal("the other one has to stay")
	}
	if err := r.pair("Old"); err != nil {
		t.Fatal(err)
	}
	until("one that is worth nothing goes by itself", func(s status) bool { return names(s) == "Paul on," && s.Notice != "" })
	if again, err := loadConfig(folder); err != nil || len(again.Connections) != 1 || again.Connections[0].User != "Paul" {
		t.Fatal("the file has to say the same", err)
	}
}

func TestWaitsForNews(t *testing.T) {
	r := newRelay(&Config{file: filepath.Join(t.TempDir(), "config.json")})
	before, began := r.status().Change, time.Now()
	time.AfterFunc(50*time.Millisecond, func() { r.note("news") })
	if now := r.wait(context.Background(), before, 5*time.Second); now == before || time.Since(began) > time.Second {
		t.Fatal("it did not hear of the news")
	}
	if now := r.wait(context.Background(), r.status().Change, 20*time.Millisecond); now != r.status().Change {
		t.Fatal("nothing was new")
	}
}
