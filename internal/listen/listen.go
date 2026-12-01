// Package listen lets one address serve plain HTTP and HTTPS: Split hands
// each connection to one of two listeners by its first byte, and
// RedirectToTLS sends a plain request on to HTTPS. It is ai-model-facade's
// internal/gateway/listeners.go, copied rather than shared, so neither
// project depends on the other.
package listen

import (
	"bufio"
	"net"
	"net/http"
	"sync"
	"time"
)

// tlsRecordHandshake is the first byte of every TLS connection: the content
// type of the ClientHello's record (RFC 8446, 5.1). No HTTP request starts
// with it, since a request line starts with a method name.
const tlsRecordHandshake = 0x16

// firstByteTimeout bounds the wait for a connection's first byte, as
// ReadHeaderTimeout bounds the wait for a request's headers, so a
// connection that sends nothing doesn't hold a goroutine forever.
const firstByteTimeout = 10 * time.Second

// Split hands each connection ln accepts to plain or secure by its first
// byte, so one address serves plain HTTP and HTTPS. Closing both closes ln.
func Split(ln net.Listener) (plain, secure net.Listener) {
	s := &split{ln: ln, open: 2, closed: make(chan struct{})}
	p := &splitListener{split: s, conns: make(chan net.Conn), closed: make(chan struct{})}
	t := &splitListener{split: s, conns: make(chan net.Conn), closed: make(chan struct{})}
	go s.run(p, t)
	return p, t
}

// split is the listener that Split reads from.
type split struct {
	ln       net.Listener
	mu       sync.Mutex
	open     int // of the two splitListeners
	closed   chan struct{}
	closeErr error
}

func (s *split) run(plain, secure *splitListener) {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			close(s.closed)
			return
		}
		go s.route(c, plain, secure)
	}
}

// route waits for c's first byte and gives c to the listener it belongs to,
// or closes it if that listener is closed.
func (s *split) route(c net.Conn, plain, secure *splitListener) {
	r := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(firstByteTimeout))
	first, err := r.Peek(1)
	c.SetReadDeadline(time.Time{})
	if err != nil {
		c.Close()
		return
	}
	to := plain
	if first[0] == tlsRecordHandshake {
		to = secure
	}
	select {
	case to.conns <- &peekedConn{Conn: c, r: r}:
	case <-to.closed:
		c.Close()
	case <-s.closed:
		c.Close()
	}
}

// release closes ln once both splitListeners are closed.
func (s *split) release() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open--; s.open == 0 {
		s.closeErr = s.ln.Close()
	}
	return s.closeErr
}

// splitListener is one of the two listeners Split returns.
type splitListener struct {
	*split
	conns     chan net.Conn
	closed    chan struct{}
	closeOnce sync.Once
}

func (l *splitListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-l.split.closed:
		return nil, net.ErrClosed
	}
}

func (l *splitListener) Close() error {
	err := net.ErrClosed
	l.closeOnce.Do(func() {
		close(l.closed)
		err = l.release()
	})
	return err
}

func (l *splitListener) Addr() net.Addr { return l.ln.Addr() }

// peekedConn is a connection whose first byte route has read, which Read
// returns again.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// RedirectToTLS answers every request with 308 to the same host, path and
// query under https://, on the port of addr, the HTTPS address it belongs
// to. 308 keeps the method and body, so a signup's POST isn't turned into a
// GET.
func RedirectToTLS(addr string) http.Handler {
	_, port, _ := net.SplitHostPort(addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		http.Redirect(w, r, "https://"+net.JoinHostPort(host, port)+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}
