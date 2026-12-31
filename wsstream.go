package main

import (
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsStream adapts a gorilla/websocket connection to net.Conn.
//
// IMPORTANT (the pitfall called out in the design notes):
// websocket.Conn.NetConn() returns the raw underlying TCP connection and
// bypasses WebSocket framing entirely. It must NOT be used as the data
// stream: bytes written to it are not WebSocket frames, and a real
// WebSocket client (Clash Mi / mihomo) will drop the connection.
// This adapter instead reads/writes whole WebSocket messages via
// ReadMessage/WriteMessage, which is what a real client speaks.
type wsStream struct {
	conn *websocket.Conn

	readMu  sync.Mutex
	rbuf    []byte // unread remainder of the current message
	readErr error

	writeMu sync.Mutex
	closed  sync.Once
}

func newWSStream(conn *websocket.Conn) *wsStream {
	s := &wsStream{conn: conn}
	// Answer pings with a control frame. WriteControl is safe to call
	// concurrently with WriteMessage.
	conn.SetPingHandler(func(appData string) error {
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(10*time.Second))
	})
	return s
}

func (s *wsStream) Read(p []byte) (int, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	for len(s.rbuf) == 0 {
		if s.readErr != nil {
			return 0, s.readErr
		}
		_, data, err := s.conn.ReadMessage()
		if err != nil {
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				s.readErr = io.EOF
			} else {
				s.readErr = err
			}
			return 0, s.readErr
		}
		s.rbuf = data
	}
	n := copy(p, s.rbuf)
	s.rbuf = s.rbuf[n:]
	return n, nil
}

func (s *wsStream) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.conn.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *wsStream) Close() error {
	var err error
	s.closed.Do(func() {
		// Best-effort close frame, then drop the socket.
		_ = s.conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""),
			time.Now().Add(5*time.Second))
		err = s.conn.Close()
	})
	return err
}

type wsAddr struct{ s string }

func (a wsAddr) Network() string { return "websocket" }
func (a wsAddr) String() string  { return a.s }

func (s *wsStream) LocalAddr() net.Addr {
	if a := s.conn.LocalAddr(); a != nil {
		return a
	}
	return wsAddr{"websocket"}
}

func (s *wsStream) RemoteAddr() net.Addr {
	if a := s.conn.RemoteAddr(); a != nil {
		return a
	}
	return wsAddr{"websocket"}
}

func (s *wsStream) SetDeadline(t time.Time) error {
	if err := s.conn.SetReadDeadline(t); err != nil {
		return err
	}
	return s.conn.SetWriteDeadline(t)
}

func (s *wsStream) SetReadDeadline(t time.Time) error  { return s.conn.SetReadDeadline(t) }
func (s *wsStream) SetWriteDeadline(t time.Time) error { return s.conn.SetWriteDeadline(t) }

var errClosed = errors.New("relay: stream closed")

var _ net.Conn = (*wsStream)(nil)
var _ = errClosed
