package main

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Dialer opens a TCP connection to addr ("host:port") through the egress
// path. In production this is the URnetwork Device's DialContext, pinned to
// one screened provider; in tests it is a plain net.Dialer.
type Dialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// StatusFunc reports egress health for /healthz (no secrets, no exit IP
// beyond what the operator chooses to expose; keep it coarse).
type StatusFunc func() (ready bool, detail string)

type Server struct {
	UUID   [16]byte
	Path   string // WebSocket path, e.g. "/ws"
	Dialer Dialer
	Status StatusFunc
	Log    *log.Logger

	upgrader websocket.Upgrader
}

func (s *Server) logger() *log.Logger {
	if s.Log != nil {
		return s.Log
	}
	return log.Default()
}

// Handler returns the HTTP handler: GET /healthz and the VLESS-over-WS
// endpoint at s.Path. TLS is terminated by Render's edge; this process
// speaks plain HTTP/WS on $PORT (see README).
func (s *Server) Handler() http.Handler {
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		// The UUID inside VLESS is the credential; Origin is not a
		// meaningful check for a native client like Clash Mi.
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ready, detail := true, "ok"
		if s.Status != nil {
			ready, detail = s.Status()
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if !ready {
			// Still 200: Render should not kill/restart the instance
			// while the egress provider is being (re)screened.
			_, _ = io.WriteString(w, "starting: "+detail+"\n")
			return
		}
		_, _ = io.WriteString(w, "ok: "+detail+"\n")
	})
	path := s.Path
	if path == "" {
		path = "/ws"
	}
	mux.HandleFunc(path, s.handleWS)
	return mux
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	wsConn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logger().Printf("ws upgrade: %v", err)
		return
	}
	stream := newWSStream(wsConn)
	defer stream.Close()

	// Bound the header read so idle sockets cannot pile up on a 512MB box.
	_ = stream.SetReadDeadline(time.Now().Add(30 * time.Second))
	dest, err := readVLESSHeader(stream, s.UUID)
	if err != nil {
		s.logger().Printf("vless header: %v", err)
		return
	}
	_ = stream.SetReadDeadline(time.Time{})

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	upstream, err := s.Dialer.DialContext(ctx, "tcp", dest)
	if err != nil {
		s.logger().Printf("dial %s: %v", dest, err)
		return
	}
	defer upstream.Close()

	if err := writeVLESSResponse(stream); err != nil {
		return
	}
	pipe(stream, upstream)
}

// pipe copies both directions until either side closes, then tears down
// both so goroutines do not linger.
func pipe(a, b net.Conn) {
	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			_ = a.Close()
			_ = b.Close()
		})
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.CopyBuffer(b, a, make([]byte, 32*1024))
		closeBoth()
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.CopyBuffer(a, b, make([]byte, 32*1024))
		closeBoth()
		done <- struct{}{}
	}()
	<-done
	<-done
}
