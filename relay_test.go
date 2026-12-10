package main

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"
)

type testClient struct {
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func dial(t *testing.T, addr string) *testClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c := &testClient{t: t, conn: conn, r: bufio.NewReader(conn)}
	c.send("HELLO " + ProtocolVersion)
	c.expect("WELCOME " + ProtocolVersion)
	return c
}

func (c *testClient) send(cmd string, body ...string) {
	c.t.Helper()
	payload := []byte(cmd)
	if len(body) > 0 {
		payload = message(cmd, []byte(body[0]))
	}
	if err := WriteFrame(c.conn, payload); err != nil {
		c.t.Fatal(err)
	}
}

func (c *testClient) read() (string, string) {
	c.t.Helper()
	c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	frame, err := ReadFrame(c.r)
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	cmd, body := splitCommand(frame)
	return cmd, string(body)
}

func (c *testClient) expect(prefix string) string {
	c.t.Helper()
	cmd, _ := c.read()
	if !strings.HasPrefix(cmd, prefix) {
		c.t.Fatalf("got %q, want %q", cmd, prefix)
	}
	return cmd
}

func startServer(t *testing.T) (string, *Hub) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	hub := NewHub(time.Minute)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go hub.Serve(conn)
		}
	}()
	return ln.Addr().String(), hub
}

func TestRelayBetweenHostAndGuest(t *testing.T) {
	addr, _ := startServer(t)
	host := dial(t, addr)
	host.send("HOST")
	code := strings.Fields(host.expect("ROOM "))[1]

	guest := dial(t, addr)
	guest.send("JOIN " + strings.ToLower(code))
	guest.expect("ROOM " + code + " guest")
	guest.expect("PEER_JOINED")
	host.expect("PEER_JOINED")

	host.send("SEND", "army\nwith newlines\x00and bytes")
	if cmd, body := guest.read(); cmd != "DATA" || body != "army\nwith newlines\x00and bytes" {
		t.Fatalf("guest got %q %q", cmd, body)
	}
	guest.send("SEND", "turn")
	if cmd, body := host.read(); cmd != "DATA" || body != "turn" {
		t.Fatalf("host got %q %q", cmd, body)
	}
}

func TestMessagesWaitForAPlayerWhoReconnects(t *testing.T) {
	addr, _ := startServer(t)
	host := dial(t, addr)
	host.send("HOST")
	code := strings.Fields(host.expect("ROOM "))[1]
	guest := dial(t, addr)
	guest.send("JOIN " + code)
	guest.expect("ROOM")
	guest.expect("PEER_JOINED")
	host.expect("PEER_JOINED")

	guest.conn.Close()
	host.expect("PEER_LEFT")
	host.send("SEND", "turn 2")

	back := dial(t, addr)
	back.send("JOIN " + code)
	back.expect("ROOM " + code + " guest")
	back.expect("PEER_JOINED")
	if cmd, body := back.read(); cmd != "DATA" || body != "turn 2" {
		t.Fatalf("got %q %q", cmd, body)
	}

	// the host can come back too
	host.conn.Close()
	back.expect("PEER_LEFT")
	host2 := dial(t, addr)
	host2.send("JOIN " + code)
	host2.expect("ROOM " + code + " host")
}

func TestErrors(t *testing.T) {
	addr, _ := startServer(t)
	c := dial(t, addr)
	c.send("JOIN NOPE1")
	c.expect("ERROR no-such-room")
	c.send("SEND", "x")
	c.expect("ERROR not-in-room")
	c.send("PING")
	c.expect("PONG")

	host := dial(t, addr)
	host.send("HOST")
	code := strings.Fields(host.expect("ROOM "))[1]
	dial(t, addr).send("JOIN " + code)
	host.expect("PEER_JOINED")
	third := dial(t, addr)
	third.send("JOIN " + code)
	third.expect("ERROR room-full")

	old, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	WriteFrame(old, []byte("HELLO 0"))
	frame, _ := ReadFrame(bufio.NewReader(old))
	if string(frame) != "ERROR version "+ProtocolVersion {
		t.Fatalf("got %q", frame)
	}
}

func TestEmptyRoomsAreSwept(t *testing.T) {
	addr, hub := startServer(t)
	host := dial(t, addr)
	host.send("HOST")
	host.expect("ROOM")
	host.conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for hub.Rooms() == 1 && time.Now().Before(deadline) {
		hub.Sweep(time.Now().Add(2 * time.Minute))
		time.Sleep(10 * time.Millisecond)
	}
	if hub.Rooms() != 0 {
		t.Fatal("room was not closed")
	}
}
