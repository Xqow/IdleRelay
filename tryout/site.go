//go:build ignore

// A website for tryouts: takes any code and says that the connection works. go run tryout/site.go
package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

func main() {
	http.HandleFunc("/api/relay/pair", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"token": "tryout", "name": "Home PC"})
	})
	http.HandleFunc("/backend", func(w http.ResponseWriter, _ *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: afk-relay\r\n\r\n")
		send := func(v any) {
			b, _ := json.Marshal(v)
			c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
		}
		send([]any{"hello", map[string]string{"name": "Home PC", "home": "8.8.4.4"}})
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
