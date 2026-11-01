package webtls

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const redirectHeaderLimit = 16 << 10

// RedirectHTTP recognizes plaintext on the existing HTTPS port. Only TLS
// connections reach ServeTLS; HTTP can neither authenticate nor run a handler.
// Classification runs outside Accept so a silent client cannot block HTTPS.
func RedirectHTTP(listener net.Listener, allowedHost func(string) bool) net.Listener {
	l := &redirectListener{
		Listener: listener, allowedHost: allowedHost,
		ready: make(chan acceptedConnection), done: make(chan struct{}),
		pending: make(map[net.Conn]struct{}), slots: make(chan struct{}, 128),
	}
	go l.run()
	return l
}

type acceptedConnection struct {
	conn net.Conn
	err  error
}

type redirectListener struct {
	net.Listener
	allowedHost func(string) bool
	ready       chan acceptedConnection
	done        chan struct{}
	slots       chan struct{}
	mu          sync.Mutex
	pending     map[net.Conn]struct{}
	closeOnce   sync.Once
	closeErr    error
}

func (l *redirectListener) Accept() (net.Conn, error) {
	select {
	case result := <-l.ready:
		return result.conn, result.err
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *redirectListener) Close() error {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		close(l.done)
		l.closeErr = l.Listener.Close()
		for conn := range l.pending {
			_ = conn.Close()
		}
	})
	return l.closeErr
}

func (l *redirectListener) run() {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			select {
			case l.ready <- acceptedConnection{err: err}:
			case <-l.done:
			}
			if temporary, ok := err.(net.Error); ok && temporary.Temporary() {
				continue
			}
			return
		}
		select {
		case l.slots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		l.mu.Lock()
		select {
		case <-l.done:
			l.mu.Unlock()
			<-l.slots
			_ = conn.Close()
			return
		default:
			l.pending[conn] = struct{}{}
		}
		l.mu.Unlock()
		go l.classify(conn)
	}
}

func (l *redirectListener) classify(conn net.Conn) {
	forwarded := false
	defer func() {
		l.mu.Lock()
		delete(l.pending, conn)
		l.mu.Unlock()
		<-l.slots
		if !forwarded {
			_ = conn.Close()
		}
	}()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	reader := bufio.NewReader(conn)
	first, err := reader.Peek(1)
	if err != nil {
		return
	}
	if first[0] >= 'A' && first[0] <= 'Z' {
		// ReadRequest reads headers only. Never read, replay or log a body,
		// including credentials accidentally posted to this plaintext port.
		request, err := http.ReadRequest(bufio.NewReader(io.LimitReader(reader, redirectHeaderLimit)))
		response := &http.Response{
			StatusCode: http.StatusBadRequest, ProtoMajor: 1, ProtoMinor: 1,
			Header: http.Header{"Cache-Control": {"no-store"}, "Connection": {"close"}},
			Body:   http.NoBody, ContentLength: 0, Close: true,
		}
		if err == nil && (request.Method == http.MethodGet || request.Method == http.MethodHead) &&
			request.URL.Host == "" && request.URL.Scheme == "" && request.RequestURI != "*" &&
			l.allowedHost != nil && l.allowedHost(request.Host) {
			target, err := url.Parse("https://" + request.Host)
			if err == nil && target.Host == request.Host && target.User == nil && target.Path == "" && target.RawQuery == "" && target.Fragment == "" {
				target.Path, target.RawPath = request.URL.Path, request.URL.RawPath
				target.RawQuery, target.ForceQuery = request.URL.RawQuery, request.URL.ForceQuery
				response.StatusCode = http.StatusPermanentRedirect
				response.Header.Set("Location", target.String())
			}
		}
		_ = response.Write(conn)
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	select {
	case l.ready <- acceptedConnection{conn: &bufferedConnection{Conn: conn, reader: reader}}:
		forwarded = true
	case <-l.done:
	}
}

type bufferedConnection struct {
	net.Conn
	reader *bufio.Reader
}

func (c *bufferedConnection) Read(p []byte) (int, error) { return c.reader.Read(p) }
