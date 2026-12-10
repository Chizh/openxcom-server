// openxcom-server relays two-player OpenXcom battles between two games
// over the internet. Each battle gets a room with a short code: one
// player opens it, the other joins with the code, and from then on
// whatever one game sends reaches the other.
package main

import (
	"flag"
	"log"
	"net"
	"os"
	"time"
)

func main() {
	addr := flag.String("listen", envOr("LISTEN", ":7777"), "address to listen on (env LISTEN)")
	ttl := flag.Duration("room-ttl", envDuration("ROOM_TTL", 30*time.Minute), "how long an empty room is kept for players to come back (env ROOM_TTL)")
	flag.Parse()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("openxcom-server protocol %s listening on %s", ProtocolVersion, ln.Addr())

	hub := NewHub(*ttl)
	go func() {
		for now := range time.Tick(time.Minute) {
			hub.Sweep(now)
		}
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if tcp, ok := conn.(*net.TCPConn); ok {
			tcp.SetKeepAlive(true)
			tcp.SetNoDelay(true)
		}
		go hub.Serve(conn)
	}
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func envDuration(name string, fallback time.Duration) time.Duration {
	if v := os.Getenv(name); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
		log.Printf("ignoring %s=%q: not a duration", name, v)
	}
	return fallback
}
