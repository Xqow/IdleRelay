package main

// What this program lets through. The website asks for connections, but these rules decide, and nothing it sends can change them.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"time"
)

// The one website reached over port 443: Minecraft asks it whether a Java account may join.
const loginServer = "sessionserver.mojang.com"

// testMode is only ever set by the tests of this repository, with -ldflags "-X main.testMode=yes". Released builds have it empty.
var testMode string

var closed = []netip.Prefix{}

func init() {
	for _, p := range []string{
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24",
		"192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	} {
		closed = append(closed, netip.MustParsePrefix(p))
	}
}

var errRefused = errors.New("The relay does not allow this address.")

// allowed says whether a connection to this address may be opened. home: the public addresses of this home, which would lead back into it.
func allowed(address string, port int, home []string) error {
	ip, err := netip.ParseAddr(address) // a number, never a name: nobody can make us look up something else
	if err != nil || !ip.Is4() {
		return errRefused
	}
	if testMode != "" && ip.IsLoopback() {
		return nil
	}
	for _, p := range closed {
		if p.Contains(ip) {
			return errRefused
		}
	}
	for _, h := range home {
		if h == ip.String() {
			return errRefused
		}
	}
	if own, err := net.InterfaceAddrs(); err == nil {
		for _, a := range own {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(net.IP(ip.AsSlice())) {
				return errRefused
			}
		}
	}
	if port != 443 && (port < 1024 || port > 65535) {
		return errRefused
	}
	return nil
}

type verdict int

const (
	more verdict = iota // not enough to tell yet
	yes
	no
)

var stunCookie = []byte{0x21, 0x12, 0xa4, 0x42}
var raknetMagic = []byte{0, 0xff, 0xff, 0, 0xfe, 0xfe, 0xfe, 0xfe, 0xfd, 0xfd, 0xfd, 0xfd, 0x12, 0x34, 0x56, 0x78}

func isStun(b []byte) bool { return len(b) >= 20 && b[0] < 4 && bytes.Equal(b[4:8], stunCookie) }

// varint reads a number the way Minecraft writes it. n is 0 when b ends too early and -1 when it is none.
func varint(b []byte) (value, n int) {
	for i := 0; i < 5; i++ {
		if i >= len(b) {
			return 0, 0
		}
		value |= int(b[i]&0x7f) << (7 * i)
		if b[i]&0x80 == 0 {
			return value, i + 1
		}
	}
	return 0, -1
}

// tcpStart looks at the first bytes of a TCP connection. Only the greeting of Minecraft Java, or a question to a STUN server ("what is my address?"), goes on.
func tcpStart(b []byte) verdict {
	if len(b) >= 8 && isStunHead(b) {
		return yes
	}
	size, n := varint(b)
	if n < 0 || n > 0 && (size < 7 || size > 1200) {
		if len(b) < 8 && len(b) > 0 && b[0] < 4 { // could still become STUN
			return more
		}
		return no
	}
	if n == 0 || len(b) < n+size {
		if n > 0 && len(b) > n && b[n] != 0 && !(len(b) < 8 && b[0] < 4) {
			return no
		}
		return more
	}
	p := b[n : n+size]
	if p[0] != 0 { // the greeting has the number 0
		return no
	}
	p = p[1:]
	if _, n = varint(p); n <= 0 { // the version
		return no
	}
	p = p[n:]
	length, n := varint(p)
	if n <= 0 || len(p) != n+length+3 { // the name of the server, its port, and one number
		return no
	}
	if next := p[len(p)-1]; next < 1 || next > 3 { // status, login or transfer
		return no
	}
	return yes
}

func isStunHead(b []byte) bool { return b[0] < 4 && bytes.Equal(b[4:8], stunCookie) }

// udpStart looks at the first datagram: Bedrock (RakNet), the newer Bedrock connections (WebRTC, which begins with STUN), or a STUN question.
func udpStart(b []byte) bool {
	if isStun(b) {
		return true
	}
	if len(b) < 17 {
		return false
	}
	switch b[0] {
	case 0x01, 0x02: // ping: time, then the magic
		return len(b) >= 25 && bytes.Equal(b[9:25], raknetMagic)
	case 0x05, 0x07: // first and second request to connect
		return bytes.Equal(b[1:17], raknetMagic)
	}
	return false
}

// tlsName returns the name of the website that a TLS connection asks for.
func tlsName(b []byte) (string, verdict) {
	if len(b) > 0 && b[0] != 0x16 {
		return "", no
	}
	if len(b) < 5 {
		return "", more
	}
	if size := int(binary.BigEndian.Uint16(b[3:5])); size > 16384 {
		return "", no
	} else if len(b) < 5+size {
		return "", more
	}
	name := ""
	stop := errors.New("seen")
	server := tls.Server(replay{bytes.NewReader(b)}, &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) { name = h.ServerName; return nil, stop }})
	_ = server.HandshakeContext(context.Background())
	if name == "" {
		return "", no
	}
	return name, yes
}

// The two web requests of NetherNet, the way Bedrock connects since 1.26.60: what a server is, and the exchange that starts a connection.
var netherRequest = regexp.MustCompile(`^(GET /v1/join(\?[A-Za-z0-9.&=_-]{0,100})?|POST /v1/join/[0-9]{1,20}) HTTP/1\.1\r\n`)

// isWeb says whether the first bytes look like the start of a web request that could be one of NetherNet.
func isWeb(b []byte) bool {
	for _, m := range []string{"GET ", "POST "} {
		if n := min(len(b), len(m)); n > 0 && string(b[:n]) == m[:n] {
			return true
		}
	}
	return false
}

// netherStart lets a web request through only when it is one of NetherNet. It waits for all of its headers, which name the server.
func netherStart(b []byte) verdict {
	end := bytes.Index(b, []byte("\r\n\r\n"))
	switch {
	case len(b) > 0 && !isWeb(b) || end > 4096 || end < 0 && len(b) > 4096:
		return no
	case end < 0:
		return more
	case netherRequest.Match(b):
		return yes
	}
	return no
}

// serverName is the name that a web request asks for, or nothing when it asks for a number.
func serverName(b []byte) string {
	request, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(b)))
	if err != nil {
		return ""
	}
	name, _, err := net.SplitHostPort(request.Host)
	if err != nil {
		name = request.Host
	}
	if net.ParseIP(name) != nil {
		return ""
	}
	return name
}

// start decides about the first bytes of a TCP connection to this port.
func start(b []byte, port int) verdict {
	if port != 443 {
		if isWeb(b) {
			return netherStart(b)
		}
		return tcpStart(b)
	}
	name, v := tlsName(b)
	if v == yes && name != loginServer {
		return no
	}
	return v
}

type replay struct{ r io.Reader }

func (c replay) Read(b []byte) (int, error)       { return c.r.Read(b) }
func (c replay) Write(b []byte) (int, error)      { return len(b), nil }
func (c replay) Close() error                     { return nil }
func (c replay) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c replay) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c replay) SetDeadline(time.Time) error      { return nil }
func (c replay) SetReadDeadline(time.Time) error  { return nil }
func (c replay) SetWriteDeadline(time.Time) error { return nil }
