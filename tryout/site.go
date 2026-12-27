//go:build ignore

// A website for tryouts: takes codes and says that the connection works. go run tryout/site.go
package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// person: codes with A are from Alex, those with B from Billie, and all others are not worth anything.
func person(code string) string { return map[string]string{"A": "Alex", "B": "Billie"}[code] }

func main() {
	http.HandleFunc("/api/relay/pair", func(w http.ResponseWriter, q *http.Request) {
		var b struct{ Code string }
		json.NewDecoder(q.Body).Decode(&b)
		one := person(b.Code[:1])
		json.NewEncoder(w).Encode(map[string]string{"id": one, "token": b.Code[:1], "name": "Home PC", "user": one})
	})
	http.HandleFunc("/backend", func(w http.ResponseWriter, q *http.Request) {
		one := person(strings.TrimPrefix(q.Header.Get("Authorization"), "Bearer "))
		if one == "" {
			w.Header().Set("X-Gone", "1")
			w.WriteHeader(403)
			return
		}
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: idle-relay\r\n\r\n")
		send := func(v any) {
			b, _ := json.Marshal(v)
			c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
		}
		send([]any{"hello", map[string]string{"id": one, "name": "Home PC", "user": one, "home": "8.8.4.4"}})
		send([]any{"about", map[string]any{"name": "Home PC", "state": "ready", "java": true, "bedrock": true, "accounts": 3}})
		go func() {
			for range time.Tick(10 * time.Second) {
				send(nil)
			}
		}()
		io.Copy(io.Discard, c)
	})
	http.ListenAndServe("127.0.0.1:18811", nil)
}
