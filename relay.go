package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"strings"
	"sync"
	"time"
)

// ProtocolVersion is the version clients must announce in HELLO.
const ProtocolVersion = "1"

// MaxFrame is the largest message accepted, enough for a battle save.
const MaxFrame = 64 << 20

// Room codes avoid letters that are easy to mix up (O/0, I/1).
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
const codeLength = 5

var errFrameTooBig = errors.New("frame too big")

// ReadFrame reads one length-prefixed frame.
func ReadFrame(r io.Reader) ([]byte, error) {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return nil, err
	}
	if size > MaxFrame {
		return nil, errFrameTooBig
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// WriteFrame writes one length-prefixed frame.
func WriteFrame(w io.Writer, payload []byte) error {
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(payload)))
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

// splitCommand splits a frame into its first line and the rest.
func splitCommand(frame []byte) (string, []byte) {
	if i := bytes.IndexByte(frame, '\n'); i >= 0 {
		return strings.TrimSpace(string(frame[:i])), frame[i+1:]
	}
	return strings.TrimSpace(string(frame)), nil
}

func message(command string, body []byte) []byte {
	if body == nil {
		return []byte(command)
	}
	out := make([]byte, 0, len(command)+1+len(body))
	out = append(out, command...)
	out = append(out, '\n')
	return append(out, body...)
}

const (
	roleHost  = 0
	roleGuest = 1
)

var roleNames = [2]string{"host", "guest"}

// client is one connected game.
type client struct {
	conn   net.Conn
	out    chan []byte
	room   *room
	role   int
	mu     sync.Mutex
	closed bool
}

func (c *client) send(msg []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.out <- msg:
	default:
		// a client that doesn't read its messages is dropped
		log.Printf("%s: send queue full, disconnecting", c.conn.RemoteAddr())
		c.closeLocked()
	}
}

func (c *client) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeLocked()
}

func (c *client) closeLocked() {
	// the writer sends what is queued, then closes the connection
	if !c.closed {
		c.closed = true
		close(c.out)
	}
}

// room pairs the two players of one battle. Messages for a player
// who is away are kept until he comes back.
type room struct {
	code       string
	players    [2]*client
	pending    [2][][]byte
	emptySince time.Time
}

// Hub keeps the rooms.
type Hub struct {
	mu      sync.Mutex
	rooms   map[string]*room
	roomTTL time.Duration
}

// NewHub creates a hub whose empty rooms are forgotten after roomTTL.
func NewHub(roomTTL time.Duration) *Hub {
	return &Hub{rooms: make(map[string]*room), roomTTL: roomTTL}
}

func (h *Hub) newCode() string {
	for {
		var sb strings.Builder
		for i := 0; i < codeLength; i++ {
			n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
			sb.WriteByte(codeAlphabet[n.Int64()])
		}
		if _, taken := h.rooms[sb.String()]; !taken {
			return sb.String()
		}
	}
}

// enter seats a client in a room and delivers what was kept for him.
// Must be called with h.mu held.
func (h *Hub) enter(r *room, c *client, role int) {
	r.players[role] = c
	c.room = r
	c.role = role
	c.send(message(fmt.Sprintf("ROOM %s %s", r.code, roleNames[role]), nil))
	if other := r.players[1-role]; other != nil {
		other.send(message("PEER_JOINED", nil))
		c.send(message("PEER_JOINED", nil))
	}
	for _, msg := range r.pending[role] {
		c.send(msg)
	}
	r.pending[role] = nil
}

// Host opens a new room with the client as host.
func (h *Hub) Host(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := &room{code: h.newCode()}
	h.rooms[r.code] = r
	h.enter(r, c, roleHost)
	log.Printf("room %s opened by %s", r.code, c.conn.RemoteAddr())
}

// Join seats the client in the free place of a room: the guest's,
// or the host's when the host comes back after losing his connection.
func (h *Hub) Join(c *client, code string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r, ok := h.rooms[strings.ToUpper(code)]
	if !ok {
		c.send(message("ERROR no-such-room", nil))
		return
	}
	role := roleGuest
	if r.players[roleGuest] != nil {
		role = roleHost
	}
	if r.players[role] != nil {
		c.send(message("ERROR room-full", nil))
		return
	}
	h.enter(r, c, role)
	log.Printf("room %s: %s joined as %s", r.code, c.conn.RemoteAddr(), roleNames[role])
}

// Relay passes a message to the other player, or keeps it for him.
func (h *Hub) Relay(c *client, body []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := c.room
	if r == nil {
		c.send(message("ERROR not-in-room", nil))
		return
	}
	msg := message("DATA", body)
	if other := r.players[1-c.role]; other != nil {
		other.send(msg)
	} else {
		r.pending[1-c.role] = append(r.pending[1-c.role], msg)
	}
}

// Leave takes a client out of its room.
func (h *Hub) Leave(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := c.room
	if r == nil || r.players[c.role] != c {
		return
	}
	r.players[c.role] = nil
	c.room = nil
	if other := r.players[1-c.role]; other != nil {
		other.send(message("PEER_LEFT", nil))
	} else {
		r.emptySince = time.Now()
	}
	log.Printf("room %s: %s left", r.code, roleNames[c.role])
}

// Sweep forgets rooms that have been empty for too long.
func (h *Hub) Sweep(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for code, r := range h.rooms {
		if r.players[0] == nil && r.players[1] == nil && now.Sub(r.emptySince) > h.roomTTL {
			delete(h.rooms, code)
			log.Printf("room %s closed", code)
		}
	}
}

// Rooms returns the number of open rooms.
func (h *Hub) Rooms() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms)
}

// Serve talks to one connected game until it disconnects.
func (h *Hub) Serve(conn net.Conn) {
	c := &client{conn: conn, out: make(chan []byte, 64)}
	go func() {
		w := bufio.NewWriter(conn)
		for msg := range c.out {
			conn.SetWriteDeadline(time.Now().Add(2 * time.Minute))
			if WriteFrame(w, msg) != nil || w.Flush() != nil {
				conn.Close() // the reader stops and closes the client
				for range c.out {
				}
				return
			}
		}
		conn.Close()
	}()
	defer func() {
		h.Leave(c)
		c.close()
	}()

	r := bufio.NewReader(conn)
	greeted := false
	for {
		// clients ping every few seconds; silence means the connection is gone
		conn.SetReadDeadline(time.Now().Add(2 * time.Minute))
		frame, err := ReadFrame(r)
		if err != nil {
			if err == errFrameTooBig {
				c.send(message("ERROR frame-too-big", nil))
			}
			return
		}
		command, body := splitCommand(frame)
		fields := strings.Fields(command)
		if len(fields) == 0 {
			continue
		}
		if !greeted {
			if fields[0] != "HELLO" || len(fields) < 2 || fields[1] != ProtocolVersion {
				c.send(message("ERROR version "+ProtocolVersion, nil))
				return
			}
			greeted = true
			c.send(message("WELCOME "+ProtocolVersion, nil))
			continue
		}
		switch fields[0] {
		case "PING":
			c.send(message("PONG", nil))
		case "HOST":
			h.Leave(c)
			h.Host(c)
		case "JOIN":
			if len(fields) < 2 {
				c.send(message("ERROR no-such-room", nil))
				continue
			}
			h.Leave(c)
			h.Join(c, fields[1])
		case "SEND":
			h.Relay(c, body)
		default:
			c.send(message("ERROR unknown-command", nil))
		}
	}
}
