package main

// The lines to the website, and the connections it asks for. This program only calls out: nothing on the internet can connect to it.

import (
	"bufio"
	"bytes"
	"context"
	cryptoRand "crypto/rand"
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
	protocol     = "1"
	mostStreams  = 400
	pingEvery    = 10 * time.Second
	silence      = 65 * time.Second
	controlGrace = time.Minute
	patience     = 10 * time.Second
)

type stream struct {
	of      *link
	ID      int64     `json:"id"`
	Label   string    `json:"label"`
	Kind    string    `json:"kind"`
	Address string    `json:"address"`
	Since   time.Time `json:"since"`
	Up      atomic.Int64
	Down    atomic.Int64
	stop    func()
}

// inWindow is set once the program has a window of its own.
var inWindow atomic.Bool

// Relay is everything that runs. One computer can serve several people: each has a link of their own, made with a code of their own.
type Relay struct {
	mu           sync.Mutex
	config       *Config
	ctx          context.Context // nil before run
	links        []*link
	next         int64     // for links and streams
	after        *handover // who takes over when this program ends
	quit         func()
	removed      bool // the user removes the program
	update       update
	autoWake     chan struct{}
	lastHint     time.Time
	asleep       bool
	localStop    func()
	localPlayers []localPlayer
	view         string
	home         []string
	streams      map[int64]*stream
	pending      int
	events       []event
	notice       string // why there is no connection any more, for who opens the window then
	total        atomic.Int64
	change       int64         // counts what the window should show anew
	changed      chan struct{} // closed at the next change
}

// link is the connection of one IdleClient user. state: "connecting", "on" or "refused".
type link struct {
	*Connection
	key     int64
	session string // per pairing and process, never stored
	expiry  *time.Timer
	state   string
	problem string
	about   about
	line    *line
	ctx     context.Context
	stop    func()
}

func (k *link) who() string {
	if k.User != "" {
		return k.User
	}
	return k.Name
}

// touch tells the window that something is new. The caller holds r.mu.
func (r *Relay) touch() {
	r.change++
	close(r.changed)
	r.changed = make(chan struct{})
}

// wait returns once something changed after that count, or when it took too long.
func (r *Relay) wait(ctx context.Context, after int64, most time.Duration) int64 {
	timer := time.NewTimer(most)
	defer timer.Stop()
	for {
		r.mu.Lock()
		now, changed := r.change, r.changed
		r.mu.Unlock()
		if now != after {
			return now
		}
		select {
		case <-changed:
			select { // a restart of the website changes everything at once: that is one change
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
			}
		case <-timer.C:
			return now
		case <-ctx.Done():
			return now
		}
	}
}

// about is what the website says about this connection. It only changes what the window shows, never what gets through.
type about struct {
	State    string `json:"state"` // checking, ready or failing; empty when the website did not say
	Why      string `json:"why"`
	Java     bool   `json:"java"`
	Bedrock  bool   `json:"bedrock"`
	Accounts int    `json:"accounts"`
	Name     string `json:"name"`
}

// event is one line of "What happened" in the window.
type event struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
}

const mostEvents = 100

// note writes down what happened, for the log and for the window. The caller must not hold r.mu.
func (r *Relay) note(format string, a ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.noted(format, a...)
}

// noted is note for who holds r.mu already. The same line again only gets a new time.
func (r *Relay) noted(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	log.Print(text)
	defer r.touch()
	if n := len(r.events); n > 0 && r.events[n-1].Text == text {
		r.events[n-1].At = time.Now().UnixMilli()
		return
	}
	r.events = append(r.events, event{time.Now().UnixMilli(), text})
	if len(r.events) > mostEvents {
		r.events = r.events[len(r.events)-mostEvents:]
	}
}

// notedFor says whose connection it is, when there are several.
func (r *Relay) notedFor(k *link, format string, a ...any) {
	if text := fmt.Sprintf(format, a...); len(r.links) > 1 {
		r.noted("%s: %s", k.who(), text)
	} else {
		r.noted("%s", text)
	}
}

func newRelay(c *Config) *Relay {
	r := &Relay{config: c, streams: map[int64]*stream{}, changed: make(chan struct{}), autoWake: make(chan struct{}, 1), quit: func() {}}
	for _, one := range c.Connections {
		r.add(one)
	}
	return r
}

// add makes the link for a connection. The caller holds r.mu, or nobody else knows r yet.
func (r *Relay) add(c *Connection) {
	r.next++
	k := &link{Connection: c, session: cryptoRand.Text(), key: r.next, state: "connecting", stop: func() {}}
	r.links = append(r.links, k)
	if r.ctx != nil {
		r.start(k)
	}
}

func (r *Relay) start(k *link) {
	k.ctx, k.stop = context.WithCancel(r.ctx)
	go r.keep(k)
}

// remove takes a link out for good. tell: the website makes its token worthless too. The caller holds r.mu.
func (r *Relay) remove(k *link, tell bool) error {
	r.links = slices.DeleteFunc(r.links, func(o *link) bool { return o == k })
	r.config.Connections = slices.DeleteFunc(r.config.Connections, func(o *Connection) bool { return o == k.Connection })
	l := k.line
	go func() {
		if l != nil && tell {
			l.send([]any{"forgot"})
		}
		k.stop()
		if l != nil {
			l.conn.Close()
		}
		r.drop(k)
	}()
	r.touch()
	return r.config.save()
}

type line struct {
	conn net.Conn
	mu   sync.Mutex
}

func (l *line) send(value any) error { return l.sendWithin(value, silence) }

// farewell tells the website that this computer goes on purpose, so nobody is warned about a broken connection. Quickly: a shutdown does not wait.
func (l *line) farewell() { l.sendWithin([]any{"bye"}, time.Second) }

func (l *line) sendWithin(value any, most time.Duration) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn.SetWriteDeadline(time.Now().Add(most))
	_, err = l.conn.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...))
	return err
}

type refusal struct {
	gone   bool // the token is worth nothing any more
	code   int
	reason string
}

func (r refusal) Error() string { return r.reason }

// secure is shared, so that a new connection can go on from an old one: less work for both sides.
var secure = &tls.Config{NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(8)}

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
		conn, err = tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(u.Hostname(), port), secure)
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
		return nil, refusal{response.Header.Get("X-Gone") != "", response.StatusCode, reason}
	}
	conn.SetDeadline(time.Time{})
	return &buffered{conn, reader}, nil
}

type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// run keeps all lines open until the program ends.
func (r *Relay) run(ctx context.Context) {
	r.mu.Lock()
	r.ctx = ctx
	for _, k := range r.links {
		r.start(k)
	}
	if r.config.DetectLocal {
		r.startLocalLocked()
	}
	r.mu.Unlock()
	<-ctx.Done()
	r.goodbye()
	r.mu.Lock()
	r.stopLocalLocked()
	r.mu.Unlock()
	r.drop(nil)
}

func (r *Relay) lines() (all []*line) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range r.links {
		if k.line != nil {
			all = append(all, k.line)
		}
	}
	return all
}

// goodbye is for every end that is meant: quitting, an update, the computer shutting down.
func (r *Relay) goodbye() {
	for _, l := range r.lines() {
		l.farewell()
	}
}

// sleep runs when the computer goes to sleep. The lines stay as they are; one that opens again meanwhile says goodbye at once.
func (r *Relay) sleep() {
	r.mu.Lock()
	r.asleep = true
	r.mu.Unlock()
	r.goodbye()
}

// wake opens every line anew: the old ones are dead or were given up.
func (r *Relay) wake() {
	r.mu.Lock()
	r.asleep = false
	r.mu.Unlock()
	for _, l := range r.lines() {
		l.conn.Close()
	}
}

// keep keeps the line of one link open until it is removed.
func (r *Relay) keep(k *link) {
	wait := time.Second
	for k.ctx.Err() == nil {
		began := time.Now()
		err := r.connect(k)
		if k.ctx.Err() != nil {
			return
		}
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		var no refusal
		r.mu.Lock()
		switch {
		case errors.As(err, &no) && no.gone:
			r.notedFor(k, "This computer is not connected as %s any more.", k.Name)
			r.notice = "The connection " + k.Name + " was removed on IdleClient, or moved to another computer."
			r.remove(k, false)
			r.mu.Unlock()
			return
		case errors.As(err, &no) && (no.code == 403 || no.code == 426):
			k.state, k.problem, wait = "refused", clean(no.reason), time.Hour
		default:
			k.state, k.problem = "connecting", "IdleClient cannot be reached right now. IdleRelay tries again by itself."
			if err != nil {
				log.Print(err)
			}
		}
		r.notedFor(k, "%s", k.problem)
		r.mu.Unlock()
		select {
		case <-k.ctx.Done():
		case <-time.After(wait + rand.N(wait/2+time.Second)): // not everybody at the same moment after the website was away
			wait = min(wait*2, 20*time.Second)
		}
	}
}

func (r *Relay) connect(k *link) error {
	r.mu.Lock()
	paused := "0"
	if r.config.Paused {
		paused = "1"
	}
	detectLocal := r.config.DetectLocal
	site := r.config.Site
	r.mu.Unlock()
	headers := map[string]string{"Upgrade": "idle-relay", "Authorization": "Bearer " + k.Token, "X-Protocol": protocol, "X-Paused": paused, "X-System": system(), "X-Version": version, "X-Goodbye": "1", "X-Relay-Session": k.session}
	if detectLocal {
		headers["X-Local"] = "1"
	}
	conn, err := call(site, headers)
	if err != nil {
		return err
	}
	l := &line{conn: conn}
	r.mu.Lock()
	if k.ctx.Err() != nil {
		r.mu.Unlock()
		conn.Close()
		return k.ctx.Err()
	}
	if k.expiry != nil {
		k.expiry.Stop()
		k.expiry = nil
	}
	k.line, k.state, k.problem, k.about = l, "on", "", about{}
	r.notedFor(k, "Connected to IdleClient.")
	late := r.config.Paused != (paused == "1") // pressed while it connected
	sendLocal := r.config.DetectLocal
	asleep := r.asleep
	var players []localPlayer
	var delay int
	if sendLocal {
		players = append([]localPlayer{}, r.localPlayers...)
		delay = r.config.localDelaySeconds()
	}
	r.mu.Unlock()
	if late {
		l.send([]any{"paused", paused == "0"})
	}
	if sendLocal {
		l.send([]any{"local", players, delay})
	}
	if asleep {
		l.farewell()
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		conn.Close()
		r.mu.Lock()
		k.line = nil
		// The control socket carries no game data. Give it time to reconnect
		// independently. Expiry only closes streams from this interruption.
		r.holdLocked(k, controlGrace)
		r.mu.Unlock()
	}()
	go func() {
		tick := time.NewTicker(pingEvery)
		defer tick.Stop()
		for {
			select {
			case <-k.ctx.Done():
				if r.ctx.Err() != nil { // the program ends
					l.farewell()
				}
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
		r.heard(k, l, site, message)
	}
}

func text(raw json.RawMessage) (s string) { json.Unmarshal(raw, &s); return }

func (r *Relay) heard(k *link, l *line, site string, m []json.RawMessage) {
	switch {
	case text(m[0]) == "hello" && len(m) > 1:
		var hello struct{ ID, Name, User, Home string }
		json.Unmarshal(m[1], &hello)
		r.mu.Lock()
		if name, user := clean(hello.Name), clean(hello.User); k.ID != hello.ID || k.Name != name || k.User != user {
			k.ID, k.Name, k.User = hello.ID, name, user
			r.config.save()
			r.touch()
		}
		r.mu.Unlock()
		r.isHome(hello.Home)
	case text(m[0]) == "about" && len(m) > 1:
		var now about
		if json.Unmarshal(m[1], &now) != nil {
			return
		}
		now.Why, now.Name = clean(now.Why), clean(now.Name)
		r.mu.Lock()
		was := k.about
		k.about = now
		if now.Name != "" && now.Name != k.Name {
			k.Name = now.Name
			r.config.save()
		}
		if now.State != was.State {
			switch now.State {
			case "ready":
				r.notedFor(k, "Checked: it works for %s.", now.works())
			case "failing":
				r.notedFor(k, "Checked: %s", now.Why)
			}
		}
		if now.Accounts != was.Accounts {
			r.notedFor(k, "%s", now.uses())
		}
		r.touch()
		r.mu.Unlock()
	case text(m[0]) == "release" && len(m) > 1:
		r.releaseHint(text(m[1]))
	case text(m[0]) == "home" && len(m) > 1:
		r.isHome(text(m[1]))
	case text(m[0]) == "open" && len(m) > 5:
		var port int
		json.Unmarshal(m[4], &port)
		go r.open(k, l, site, text(m[1]), text(m[2]), text(m[3]), port, clean(text(m[5])))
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

func (a about) works() string {
	switch {
	case a.Java && a.Bedrock:
		return "Java and Bedrock"
	case a.Java:
		return "Java"
	}
	return "Bedrock"
}

func (a about) uses() string {
	switch a.Accounts {
	case 0:
		return "No account uses this connection any more."
	case 1:
		return "1 account uses this connection."
	}
	return fmt.Sprintf("%d accounts use this connection.", a.Accounts)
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

func (r *Relay) open(k *link, l *line, site, ticket, kind, address string, port int, label string) {
	fail := func(reason string) { l.send([]any{"failed", ticket, reason}) }
	r.mu.Lock()
	err := allowed(address, port, r.home)
	paused, full := r.config.Paused || k.line != l, len(r.streams)+r.pending >= mostStreams
	if err == nil && !paused && !full {
		r.pending++
		defer func() { r.mu.Lock(); r.pending--; r.mu.Unlock() }()
	}
	r.mu.Unlock()
	switch {
	case err != nil || kind != "tcp" && kind != "tls" && kind != "udp" || strings.ContainsAny(ticket, "\r\n"):
		r.note("Refused a connection to %s:%d: only Minecraft servers on the internet are allowed.", clean(address), port)
		fail(errRefused.Error())
		return
	case paused:
		fail("The relay is paused.")
		return
	case full:
		fail("The relay is full.")
		return
	}
	secured := kind == "tls" // a TCP connection that this program encrypts, so that it can read what goes out
	if secured {
		kind = "tcp"
	}
	out, err := net.DialTimeout(kind+"4", net.JoinHostPort(address, strconv.Itoa(port)), patience)
	if u, ok := out.(*net.UDPConn); ok && err == nil {
		u.SetReadBuffer(1 << 20) // a world arrives in bursts
	}
	if err != nil {
		var slow net.Error
		if errors.As(err, &slow) && slow.Timeout() {
			fail("The server did not answer.")
		} else {
			fail("The server is offline or the address is wrong.")
		}
		return
	}
	in, err := call(site, map[string]string{"Upgrade": "idle-stream", "Authorization": "Bearer " + k.Token, "X-Ticket": ticket})
	if err != nil {
		out.Close()
		return
	}
	var once sync.Once
	s := &stream{of: k, Label: label, Kind: kind, Address: net.JoinHostPort(address, strconv.Itoa(port)), Since: time.Now()}
	s.stop = func() { once.Do(func() { in.Close(); out.Close() }) }
	defer s.stop()
	r.mu.Lock()
	if r.config.Paused || k.line != l {
		r.mu.Unlock()
		return
	}
	r.next++
	s.ID = r.next
	r.streams[s.ID] = s
	r.touch()
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.streams, s.ID); r.touch(); r.mu.Unlock() }()
	if kind == "tcp" {
		r.tcp(s, in, out, port, secured)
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

func (r *Relay) tcp(s *stream, in, out net.Conn, port int, secured bool) {
	// Nothing leaves before it is clear that this is Minecraft.
	rule := func(b []byte) verdict { return start(b, port) }
	if secured {
		rule = netherStart // the only thing Minecraft asks over an encrypted connection to a server
	}
	first, part := []byte{}, make([]byte, 4096)
	in.SetReadDeadline(time.Now().Add(15 * time.Second))
	for v := more; v != yes; {
		n, err := in.Read(part)
		first = append(first, part[:n]...)
		if v = rule(first); v == no || v == more && (err != nil || len(first) > 20000) {
			if len(first) > 0 {
				r.note("Closed a connection to %s: it was not Minecraft.", s.Address)
			}
			return
		}
	}
	in.SetReadDeadline(time.Time{})
	if secured {
		// Minecraft servers have certificates of their own making or none that fit, and the game does not check them. The login itself is signed.
		server := tls.Client(out, &tls.Config{ServerName: serverName(first), InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}})
		ctx, cancel := context.WithTimeout(context.Background(), patience)
		defer cancel()
		if server.HandshakeContext(ctx) != nil {
			return
		}
		out = server
	}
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
		reader, size, begun := bufio.NewReaderSize(in, 8192), make([]byte, 2), false
		var room []byte
		for {
			if _, err := io.ReadFull(reader, size); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(size))
			if n > len(room) {
				room = make([]byte, max(n, 2048))
			}
			data := room[:n]
			if _, err := io.ReadFull(reader, data); err != nil {
				return
			}
			if !begun {
				if !udpStart(data) {
					r.note("Closed a connection to %s: it was not Minecraft.", s.Address)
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

// Caller holds r.mu. A stopped timer may already be waiting on the lock.
func (r *Relay) holdLocked(k *link, grace time.Duration) {
	var held []*stream
	for _, s := range r.streams {
		if s.of == k {
			held = append(held, s)
		}
	}
	if len(held) == 0 {
		return
	}
	var expiry *time.Timer
	expiry = time.AfterFunc(grace, func() {
		r.mu.Lock()
		expired := k.expiry == expiry
		if expired {
			k.expiry = nil
		}
		r.mu.Unlock()
		if expired {
			for _, s := range held {
				s.stop()
			}
		}
	})
	k.expiry = expiry
}

// drop closes what is open: of one link, or everything.
func (r *Relay) drop(of *link) {
	r.mu.Lock()
	var list []*stream
	for _, s := range r.streams {
		if of == nil || s.of == of {
			list = append(list, s)
		}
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
	var lines []*line
	for _, k := range r.links {
		if k.line != nil {
			lines = append(lines, k.line)
		}
	}
	r.mu.Unlock()
	if on {
		r.drop(nil)
		r.note("You paused it. Nothing gets through.")
	} else {
		r.note("You resumed it.")
	}
	for _, l := range lines {
		go l.send([]any{"paused", on})
	}
	return err
}

// pair trades a code from the website for a token. It comes on top of the connections that are there.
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
		return errors.New("IdleClient cannot be reached. Check your internet connection.")
	}
	defer response.Body.Close()
	var answer struct{ ID, Token, Name, User, Error string }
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
	defer r.mu.Unlock()
	one := &Connection{ID: answer.ID, Token: answer.Token, Name: clean(answer.Name), User: clean(answer.User)}
	for _, k := range slices.Clone(r.links) {
		if one.ID != "" && k.ID == one.ID { // the same one again, with a new token
			r.remove(k, false)
		}
	}
	if len(r.links) == 0 {
		r.config.Paused = false
	}
	r.notice = ""
	r.config.Connections = append(r.config.Connections, one)
	r.add(one)
	if one.User != "" {
		r.noted("Connected this computer as %s of %s.", one.Name, one.User)
	} else {
		r.noted("Connected this computer as %s.", one.Name)
	}
	return r.config.save()
}

// forget disconnects one user for good.
func (r *Relay) forget(key int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range r.links {
		if k.key == key {
			r.notedFor(k, "You disconnected %s.", k.Name)
			return r.remove(k, true)
		}
	}
	return nil // gone already
}

type status struct {
	Change      int64        `json:"change"`
	State       string       `json:"state"` // of all together: new, connecting, on or refused
	Notice      string       `json:"notice"`
	Connections []linkView   `json:"connections"`
	Site        string       `json:"site"`
	Paused      bool         `json:"paused"`
	Version     string       `json:"version"`
	Startup     *bool        `json:"startup"`
	Total       int64        `json:"total"`
	Streams     []streamView `json:"streams"`
	Events      []event      `json:"events"`
	Window      bool         `json:"window"` // shown in its own window, and not in the browser
	Tray        bool         `json:"tray"`
	System      string       `json:"system"`
	Place       string       `json:"place"` // where the program is
	Installed   bool         `json:"installed"`
	AutoUpdate  bool         `json:"autoUpdate"`
	Update      update       `json:"update"`
	Local       localStatus  `json:"local"`
	View        string       `json:"view,omitempty"`
}
type linkView struct {
	Key     int64  `json:"key"`
	Name    string `json:"name"`
	User    string `json:"user"`
	State   string `json:"state"`
	Problem string `json:"problem"`
	About   about  `json:"about"`
}
type streamView struct {
	ID      int64  `json:"id"`
	Who     int64  `json:"who"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Address string `json:"address"`
	Since   int64  `json:"since"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
}

// state of all links together. on: how many are connected. The caller holds r.mu.
func (r *Relay) state() (state string, on int) {
	state = "new"
	for _, k := range r.links {
		if k.state == "on" {
			on++
		}
		if state == "new" || state == "refused" {
			state = k.state
		}
	}
	if on > 0 {
		state = "on"
	}
	return state, on
}

func (r *Relay) status() status {
	startup, installed := startsWithComputer(), isInstalled()
	r.mu.Lock()
	defer r.mu.Unlock()
	state, _ := r.state()
	players := []localPlayer{}
	if r.config.DetectLocal && len(r.localPlayers) > 0 {
		players = append(players, r.localPlayers...)
	}
	s := status{
		Change: r.change, State: state, Notice: r.notice, Connections: []linkView{}, Site: r.config.Site,
		Paused: r.config.Paused, Version: version, Startup: startup, Total: r.total.Load(),
		Streams: []streamView{}, Events: append([]event{}, r.events...), Window: inWindow.Load(),
		Tray: hasTray, System: runtime.GOOS, Place: appPath(), Installed: installed,
		AutoUpdate: !r.config.NoUpdates, Update: r.update,
		Local: localStatus{On: r.config.DetectLocal, Delay: r.config.localDelaySeconds(), Players: players, Supported: localDetectSupported},
		View:  r.view,
	}
	for _, k := range r.links {
		s.Connections = append(s.Connections, linkView{k.key, k.Name, k.User, k.state, k.problem, k.about})
	}
	for _, x := range r.streams {
		s.Streams = append(s.Streams, streamView{x.ID, x.of.key, x.Label, x.Kind, x.Address, x.Since.UnixMilli(), x.Up.Load(), x.Down.Load()})
	}
	sort.Slice(s.Streams, func(i, j int) bool { return s.Streams[i].ID < s.Streams[j].ID })
	return s
}

// glance is what the icon in the tray shows: "on", "paused" or "wait", and a line of text. ready: there is something to pause.
func (r *Relay) glance() (icon, text string, paused, ready bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, on := r.state()
	switch {
	case state == "new" || state == "refused":
		return "wait", "Not connected yet", false, false
	case r.config.Paused:
		return "paused", "Paused", true, true
	case state != "on":
		return "wait", "Connecting ...", false, true
	}
	text = "Connected"
	if on < len(r.links) {
		text = fmt.Sprintf("%d of %d connected", on, len(r.links))
	}
	switch n := len(r.streams); n {
	case 0:
		text += ", nothing open right now"
	case 1:
		text += ", 1 connection open"
	default:
		text += fmt.Sprintf(", %d connections open", n)
	}
	return "on", text, false, true
}

func (r *Relay) toggle() {
	r.mu.Lock()
	paused := r.config.Paused
	r.mu.Unlock()
	r.pause(!paused)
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
