package main

// The line to the website, and the connections it asks for. This program only calls out: nothing on the internet can connect to it.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	protocol    = "1"
	mostStreams = 400
	pingEvery   = 10 * time.Second
	silence     = 35 * time.Second
	patience    = 10 * time.Second
)

type stream struct {
	ID      int64     `json:"id"`
	Label   string    `json:"label"`
	Kind    string    `json:"kind"`
	Address string    `json:"address"`
	Since   time.Time `json:"since"`
	Up      atomic.Int64
	Down    atomic.Int64
	stop    func()
}

// Relay is everything that runs. state: "new" (needs a code), "connecting", "on", "refused" (needs a new code).
type Relay struct {
	mu      sync.Mutex
	config  *Config
	state   string
	problem string
	home    []string
	line    *line
	streams map[int64]*stream
	pending int
	next    int64
	total   atomic.Int64
	wake    chan struct{}
}

func newRelay(c *Config) *Relay {
	r := &Relay{config: c, state: "connecting", streams: map[int64]*stream{}, wake: make(chan struct{}, 1)}
	if c.Token == "" {
		r.state = "new"
	}
	return r
}

type line struct {
	conn net.Conn
	mu   sync.Mutex
}

func (l *line) send(value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn.SetWriteDeadline(time.Now().Add(silence))
	_, err = l.conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...))
	return err
}

type refusal struct {
	code   int
	reason string
}

func (r refusal) Error() string { return r.reason }

// call opens one connection to the website and turns it into a plain stream.
func call(site string, headers map[string]string) (net.Conn, error) {
	u, err := url.Parse(site)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: patience, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if u.Scheme == "https" {
		port := u.Port()
		if port == "" {
			port = "443"
		}
		conn, err = tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(u.Hostname(), port), &tls.Config{ServerName: u.Hostname(), NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.Dial("tcp", u.Host)
	}
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "GET /backend HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\n", u.Host)
	for k, v := range headers {
		fmt.Fprintf(&b, "%s: %s\r\n", k, v)
	}
	b.WriteString("\r\n")
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err = io.WriteString(conn, b.String()); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if err != nil {
		conn.Close()
		return nil, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		conn.Close()
		reason, _ := url.PathUnescape(response.Header.Get("X-Reason"))
		if reason == "" {
			reason = "The website answered " + strconv.Itoa(response.StatusCode) + "."
		}
		return nil, refusal{response.StatusCode, reason}
	}
	conn.SetDeadline(time.Time{})
	return &buffered{conn, reader}, nil
}

type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// run keeps the line open until the program ends.
func (r *Relay) run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		r.mu.Lock()
		token, site, idle := r.config.Token, r.config.Site, r.state == "new" || r.state == "refused"
		r.mu.Unlock()
		if !idle {
			began := time.Now()
			err := r.connect(ctx, site, token)
			if time.Since(began) > time.Minute {
				wait = time.Second
			}
			var no refusal
			r.mu.Lock()
			if r.config.Token == token && ctx.Err() == nil { // not another one meanwhile
				if errors.As(err, &no) && (no.code == 403 || no.code == 426) {
					r.state, r.problem = "refused", no.reason
				} else {
					r.state, r.problem = "connecting", "The website cannot be reached right now. It tries again by itself."
				}
				log.Print(r.problem)
			}
			r.mu.Unlock()
		}
		if idle {
			wait = time.Hour
		}
		select {
		case <-ctx.Done():
		case <-r.wake:
			wait = time.Second
		case <-time.After(wait + rand.N(wait/2+time.Second)): // not everybody at the same moment after the website was away
			wait = min(wait*2, 20*time.Second)
		}
	}
}

func (r *Relay) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Relay) connect(ctx context.Context, site, token string) error {
	r.mu.Lock()
	paused := "0"
	if r.config.Paused {
		paused = "1"
	}
	r.mu.Unlock()
	conn, err := call(site, map[string]string{"Upgrade": "afk-relay", "Authorization": "Bearer " + token, "X-Protocol": protocol, "X-Paused": paused, "X-System": system(), "X-Version": version})
	if err != nil {
		return err
	}
	l := &line{conn: conn}
	r.mu.Lock()
	if r.config.Token != token {
		r.mu.Unlock()
		conn.Close()
		return errors.New("replaced")
	}
	r.line, r.state, r.problem = l, "on", ""
	r.mu.Unlock()
	log.Print("Connected to the website.")
	done := make(chan struct{})
	defer func() {
		close(done)
		conn.Close()
		r.mu.Lock()
		r.line = nil
		r.mu.Unlock()
		r.drop()
	}()
	go func() {
		tick := time.NewTicker(pingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				conn.Close()
				return
			case <-done:
				return
			case <-tick.C:
				if l.send(nil) != nil {
					conn.Close()
				}
			}
		}
	}()
	size := make([]byte, 4)
	for {
		conn.SetReadDeadline(time.Now().Add(silence))
		if _, err := io.ReadFull(conn, size); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(size)
		if n > 65536 {
			return errors.New("the website sent too much")
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(conn, body); err != nil {
			return err
		}
		var message []json.RawMessage
		if json.Unmarshal(body, &message) != nil || len(message) == 0 {
			continue // a ping
		}
		r.heard(l, site, token, message)
	}
}

func text(raw json.RawMessage) (s string) { json.Unmarshal(raw, &s); return }

func (r *Relay) heard(l *line, site, token string, m []json.RawMessage) {
	switch {
	case text(m[0]) == "hello" && len(m) > 1:
		var hello struct{ Name, Home string }
		json.Unmarshal(m[1], &hello)
		r.mu.Lock()
		r.config.Name = hello.Name
		r.config.save()
		r.mu.Unlock()
		r.isHome(hello.Home)
	case text(m[0]) == "home" && len(m) > 1:
		r.isHome(text(m[1]))
	case text(m[0]) == "open" && len(m) > 5:
		var port int
		json.Unmarshal(m[4], &port)
		go r.open(l, site, token, text(m[1]), text(m[2]), text(m[3]), port, clean(text(m[5])))
	}
}

// isHome adds an address of this home. The website can only add some, never take one away.
func (r *Relay) isHome(address string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if address != "" && !slices.Contains(r.home, address) && len(r.home) < 50 {
		r.home = append(r.home, address)
	}
}

func clean(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return -1
		}
		return c
	}, s)
	if c := []rune(s); len(c) > 80 {
		s = string(c[:80])
	}
	return s
}

func (r *Relay) open(l *line, site, token, ticket, kind, address string, port int, label string) {
	fail := func(reason string) { l.send([]any{"failed", ticket, reason}) }
	r.mu.Lock()
	err := allowed(address, port, r.home)
	paused, full := r.config.Paused || r.line != l, len(r.streams)+r.pending >= mostStreams
	if err == nil && !paused && !full {
		r.pending++
		defer func() { r.mu.Lock(); r.pending--; r.mu.Unlock() }()
	}
	r.mu.Unlock()
	switch {
	case err != nil || kind != "tcp" && kind != "udp" || strings.ContainsAny(ticket, "\r\n"):
		log.Printf("Refused %s %s:%d", clean(kind), clean(address), port)
		fail(errRefused.Error())
		return
	case paused:
		fail("The relay is paused.")
		return
	case full:
		fail("The relay is full.")
		return
	}
	out, err := net.DialTimeout(kind+"4", net.JoinHostPort(address, strconv.Itoa(port)), patience)
	if err != nil {
		var slow net.Error
		if errors.As(err, &slow) && slow.Timeout() {
			fail("The server did not answer.")
		} else {
			fail("The server is offline or the address is wrong.")
		}
		return
	}
	in, err := call(site, map[string]string{"Upgrade": "afk-stream", "Authorization": "Bearer " + token, "X-Ticket": ticket})
	if err != nil {
		out.Close()
		return
	}
	var once sync.Once
	s := &stream{Label: label, Kind: kind, Address: net.JoinHostPort(address, strconv.Itoa(port)), Since: time.Now()}
	s.stop = func() { once.Do(func() { in.Close(); out.Close() }) }
	defer s.stop()
	r.mu.Lock()
	if r.config.Paused || r.line != l {
		r.mu.Unlock()
		return
	}
	r.next++
	s.ID = r.next
	r.streams[s.ID] = s
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.streams, s.ID); r.mu.Unlock() }()
	if kind == "tcp" {
		r.tcp(s, in, out, port)
	} else {
		r.udp(s, in, out)
	}
}

type counter struct {
	w    io.Writer
	n, t *atomic.Int64
}

func (c counter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n.Add(int64(n))
	c.t.Add(int64(n))
	return n, err
}

func (r *Relay) tcp(s *stream, in, out net.Conn, port int) {
	// Nothing leaves before it is clear that this is Minecraft.
	first, part := []byte{}, make([]byte, 4096)
	in.SetReadDeadline(time.Now().Add(15 * time.Second))
	for v := more; v != yes; {
		n, err := in.Read(part)
		first = append(first, part[:n]...)
		if v = start(first, port); v == no || v == more && (err != nil || len(first) > 20000) {
			if len(first) > 0 {
				log.Printf("Closed a connection to %s: it was not Minecraft.", s.Address)
			}
			return
		}
	}
	in.SetReadDeadline(time.Time{})
	up, down := counter{out, &s.Up, &r.total}, counter{in, &s.Down, &r.total}
	if _, err := io.Copy(up, bytes.NewReader(first)); err != nil {
		return
	}
	go func() { io.Copy(up, in); s.stop() }()
	io.Copy(down, out)
}

// udp: every datagram has its length in front, two bytes.
func (r *Relay) udp(s *stream, in, out net.Conn) {
	up, down := counter{out, &s.Up, &r.total}, counter{in, &s.Down, &r.total}
	var once sync.Once
	proven := make(chan struct{})
	go func() {
		defer s.stop()
		defer once.Do(func() { close(proven) })
		reader, size, begun := bufio.NewReaderSize(in, 65536), make([]byte, 2), false
		for {
			if _, err := io.ReadFull(reader, size); err != nil {
				return
			}
			data := make([]byte, binary.BigEndian.Uint16(size))
			if _, err := io.ReadFull(reader, data); err != nil {
				return
			}
			if !begun {
				if !udpStart(data) {
					log.Printf("Closed a connection to %s: it was not Minecraft.", s.Address)
					return
				}
				begun = true
				once.Do(func() { close(proven) })
			}
			up.Write(data) // a datagram that does not leave is lost, as in any network
		}
	}()
	<-proven
	buffer, failures := make([]byte, 2+65535), 0
	for {
		n, err := out.Read(buffer[2:])
		if err != nil {
			if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
				return
			}
			if failures++; failures > 50 {
				return
			}
			time.Sleep(200 * time.Millisecond) // "port unreachable" comes as an error too, and does not have to be the end
			continue
		}
		failures = 0
		binary.BigEndian.PutUint16(buffer, uint16(n))
		in.SetWriteDeadline(time.Now().Add(silence))
		if _, err := down.Write(buffer[:2+n]); err != nil {
			return
		}
	}
}

func (r *Relay) drop() {
	r.mu.Lock()
	list := make([]*stream, 0, len(r.streams))
	for _, s := range r.streams {
		list = append(list, s)
	}
	r.mu.Unlock()
	for _, s := range list {
		s.stop()
	}
}

// pause is the kill switch: everything closes at once and nothing new opens, also after a restart.
func (r *Relay) pause(on bool) error {
	r.mu.Lock()
	r.config.Paused = on
	err := r.config.save()
	l := r.line
	r.mu.Unlock()
	if on {
		r.drop()
		log.Print("Paused.")
	} else {
		log.Print("Goes on.")
	}
	if l != nil {
		go l.send([]any{"paused", on})
	}
	return err
}

// pair trades a code from the website for the token of this relay.
func (r *Relay) pair(code string) error {
	r.mu.Lock()
	site := r.config.Site
	r.mu.Unlock()
	body, _ := json.Marshal(map[string]string{"code": code})
	request, err := http.NewRequest("POST", strings.TrimRight(site, "/")+"/api/relay/pair", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Alts", "1")
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("The website cannot be reached. Check your internet connection.")
	}
	defer response.Body.Close()
	var answer struct{ Token, Name, Error string }
	json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&answer)
	if response.StatusCode != 200 || answer.Token == "" {
		if answer.Error == "" {
			answer.Error = "The website did not take the code. Try again."
		}
		return errors.New(answer.Error)
	}
	if strings.ContainsAny(answer.Token, "\r\n") {
		return errors.New("The website sent something strange.")
	}
	r.mu.Lock()
	r.config.Token, r.config.Name, r.config.Paused = answer.Token, answer.Name, false
	r.state, r.problem = "connecting", ""
	err = r.config.save()
	old := r.line
	r.mu.Unlock()
	if old != nil {
		old.conn.Close()
	}
	r.poke()
	return err
}

// forget disconnects this computer for good.
func (r *Relay) forget() error {
	r.mu.Lock()
	r.config.Token, r.config.Name = "", ""
	r.state, r.problem = "new", ""
	err := r.config.save()
	old := r.line
	r.mu.Unlock()
	if old != nil {
		old.conn.Close()
	}
	r.drop()
	return err
}

type status struct {
	State   string       `json:"state"`
	Problem string       `json:"problem"`
	Name    string       `json:"name"`
	Site    string       `json:"site"`
	Paused  bool         `json:"paused"`
	Version string       `json:"version"`
	Startup *bool        `json:"startup"`
	Total   int64        `json:"total"`
	Streams []streamView `json:"streams"`
}
type streamView struct {
	ID      int64  `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Since   int64  `json:"since"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
}

func (r *Relay) status() status {
	startup := startsWithComputer()
	r.mu.Lock()
	defer r.mu.Unlock()
	s := status{State: r.state, Problem: r.problem, Name: r.config.Name, Site: r.config.Site, Paused: r.config.Paused, Version: version, Startup: startup, Total: r.total.Load(), Streams: []streamView{}}
	for _, x := range r.streams {
		s.Streams = append(s.Streams, streamView{x.ID, x.Label, x.Kind, x.Address, x.Since.UnixMilli(), x.Up.Load(), x.Down.Load()})
	}
	sort.Slice(s.Streams, func(i, j int) bool { return s.Streams[i].ID < s.Streams[j].ID })
	return s
}

func system() string {
	name := map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}[runtime.GOOS]
	if name == "" {
		name = runtime.GOOS
	}
	if runtime.GOOS == "linux" && strings.HasPrefix(runtime.GOARCH, "arm") {
		name += " on ARM"
	}
	return name
}
