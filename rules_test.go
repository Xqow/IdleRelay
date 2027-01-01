package main

import (
	"crypto/tls"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestAddresses(t *testing.T) {
	back := realRules()
	defer back()
	for _, bad := range []string{"127.0.0.1", "10.1.2.3", "192.168.178.1", "172.16.0.1", "172.31.255.255", "100.64.0.1", "169.254.169.254", "0.0.0.0", "224.0.0.1", "255.255.255.255", "198.18.0.1",
		"localhost", "example.net", "::1", "::ffff:192.168.0.1", "fe80::1", "2001:4860:4860::8888", "010.0.0.1", "0x7f.0.0.1", "2130706433", "", " 8.8.4.4"} {
		if allowed(bad, 25565, nil) == nil {
			t.Errorf("%q got through", bad)
		}
	}
	for _, port := range []int{-1, 0, 22, 25, 53, 80, 445, 1023, 65536} {
		if allowed("8.8.4.4", port, nil) == nil {
			t.Errorf("port %d got through", port)
		}
	}
	for _, port := range []int{443, 1024, 3478, 19132, 25565, 65535} {
		if allowed("8.8.4.4", port, nil) != nil {
			t.Errorf("port %d is refused", port)
		}
	}
	if allowed("8.8.4.4", 25565, []string{"8.8.4.4"}) == nil {
		t.Error("the own home got through")
	}
}

func realRules() func() { old := testMode; testMode = ""; return func() { testMode = old } }

func greeting(name string, next byte) []byte {
	p := append([]byte{0, 0x86, 0x06, byte(len(name))}, name...)
	p = append(p, 0x63, 0xdd, next)
	return append([]byte{byte(len(p))}, p...)
}

func TestOnlyMinecraft(t *testing.T) {
	stun := append([]byte{0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42}, make([]byte, 12)...)
	for name, b := range map[string][]byte{"login": greeting("play.example.net", 2), "status": greeting("x", 1), "with more behind it": append(greeting("play.example.net", 2), 5, 0, 1), "stun": stun} {
		if start(b, 25565) != yes {
			t.Error(name, "is refused")
		}
		for i := 0; i < 8 && i < len(b); i++ { // arriving in small pieces
			if start(b[:i], 25565) == no {
				t.Error(name, "is refused after", i, "bytes")
			}
		}
	}
	for name, b := range map[string][]byte{"web": []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"), "mail": []byte("EHLO example.net\r\n"), "ssh": []byte("SSH-2.0-OpenSSH_9.6\r\n"), "tls": hello(t, "example.net"), "redis": []byte("*1\r\n$4\r\nPING\r\n"), "wrong step": greeting("x", 9),
		"mysql": {0x20, 0, 0, 1, 0x85, 0xa6, 0x3f, 0x20, 0, 0, 0, 1, 0x21, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}} {
		if start(b, 25565) == yes {
			t.Error(name, "got through")
		}
	}
	if start(hello(t, loginServer), 443) != yes || start(hello(t, loginServer)[:60], 443) != more {
		t.Error("the login server is refused")
	}
	for _, b := range [][]byte{hello(t, "example.net"), hello(t, "sessionserver.mojang.com.example.net"), hello(t, ""), []byte("GET / HTTP/1.1\r\n\r\n"), greeting("x", 2)} {
		if start(b, 443) == yes {
			t.Errorf("%q got through on 443", b[:10])
		}
	}
	ask := func(line string) []byte {
		return []byte(line + " HTTP/1.1\r\nHost: play.example.net:19132\r\nConnection: close\r\n\r\n")
	}
	for _, line := range []string{"GET /v1/join", "GET /v1/join?version=1.26.70&protocol=2259&platform=12", "POST /v1/join/12345678901234567890"} {
		b := ask(line)
		if start(b, 19132) != yes || netherStart(b) != yes {
			t.Error(line, "is refused")
		}
		for i := 0; i < len(b); i++ { // arriving in small pieces
			if start(b[:i], 19132) == no || netherStart(b[:i]) == no {
				t.Error(line, "is refused after", i, "bytes")
			}
		}
		if serverName(b) != "play.example.net" {
			t.Error("the name of the server is", serverName(b))
		}
	}
	for _, line := range []string{"GET /v1/joins", "GET /v1/join/../admin", "POST /v1/join", "POST /v1/join/abc", "DELETE /v1/join/1", "GET http://example.net/v1/join"} {
		if start(ask(line), 19132) == yes || netherStart(ask(line)) == yes {
			t.Error(line, "got through")
		}
	}
	if netherStart(greeting("x", 2)) == yes || netherStart(hello(t, "example.net")) == yes || start(ask("GET /v1/join"), 443) == yes {
		t.Error("something else got through where only NetherNet may")
	}
	magic := func(id byte, skip int) []byte {
		return append(append([]byte{id}, make([]byte, skip)...), append(raknetMagic, 1, 2, 3)...)
	}
	for name, b := range map[string][]byte{"ping": magic(1, 8), "connect": magic(5, 0), "stun": stun} {
		if !udpStart(b) {
			t.Error(name, "is refused")
		}
	}
	dns := binary.BigEndian.AppendUint16(nil, 0x1234)
	for name, b := range map[string][]byte{"dns": append(dns, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0, 0, 1, 0, 1), "nothing": {}, "short": {1, 2}, "quic": append([]byte{0xc0}, make([]byte, 1200)...)} {
		if udpStart(b) {
			t.Error(name, "got through")
		}
	}
}

func hello(t *testing.T, name string) []byte {
	a, b := net.Pipe()
	go func() {
		c := tls.Client(a, &tls.Config{ServerName: name, InsecureSkipVerify: true})
		c.Handshake()
	}()
	buffer := make([]byte, 20000)
	b.SetReadDeadline(time.Now().Add(5 * time.Second))
	n := 0
	for n < 5 || n < 5+int(binary.BigEndian.Uint16(buffer[3:5])) {
		m, err := b.Read(buffer[n:])
		if err != nil {
			t.Fatal(err)
		}
		n += m
	}
	a.Close()
	b.Close()
	return buffer[:n]
}
