// Package netgate is the only way out of a check container. The container has no network of its own; a small helper in it
// passes connections through its standard input and output to this machine, where a proxy lets them reach allowed hosts.
package netgate

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// Frames are type(1) stream(4) length(4) data. Each side may have window bytes under way per stream, so a slow reader
// holds up nobody else.
const (
	fOpen = iota
	fData
	fEnd   // no more data in this direction
	fClose // the stream is gone
	fMore  // the reader took this many bytes

	window = 1 << 20
	maxLen = 64 << 10
)

type Mux struct {
	r       io.Reader
	w       io.Writer
	wmu     sync.Mutex
	mu      sync.Mutex
	streams map[uint32]*Stream
	next    uint32
	in      chan *Stream
	done    chan struct{}
	once    sync.Once
}

func New(r io.Reader, w io.Writer) *Mux {
	m := &Mux{r: r, w: w, streams: map[uint32]*Stream{}, in: make(chan *Stream, 64), done: make(chan struct{})}
	go m.read()
	return m
}

func (m *Mux) send(t byte, id uint32, b []byte) error {
	h := make([]byte, 9, 9+len(b))
	h[0] = t
	binary.BigEndian.PutUint32(h[1:], id)
	binary.BigEndian.PutUint32(h[5:], uint32(len(b)))
	m.wmu.Lock()
	defer m.wmu.Unlock()
	_, err := m.w.Write(append(h, b...))
	return err
}

func (m *Mux) read() {
	defer m.Close()
	h := make([]byte, 9)
	for {
		if _, err := io.ReadFull(m.r, h); err != nil {
			return
		}
		id, n := binary.BigEndian.Uint32(h[1:]), binary.BigEndian.Uint32(h[5:])
		if n > maxLen {
			return
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(m.r, b); err != nil {
			return
		}
		m.mu.Lock()
		s := m.streams[id]
		if h[0] == fOpen && s == nil && len(m.streams) < 1024 {
			s = m.stream(id)
			m.mu.Unlock()
			select {
			case m.in <- s:
			case <-m.done:
				return
			}
			continue
		}
		m.mu.Unlock()
		if s == nil {
			continue
		}
		s.mu.Lock()
		switch h[0] {
		case fData:
			if len(s.buf)+len(b) > window {
				s.mu.Unlock()
				return // the other side does not keep to the rules
			}
			s.buf = append(s.buf, b...)
		case fEnd:
			s.eof = true
		case fClose:
			s.gone = true
		case fMore:
			if n == 4 {
				s.credit += int(binary.BigEndian.Uint32(b))
			}
		}
		s.cond.Broadcast()
		s.mu.Unlock()
		if h[0] == fClose {
			m.forget(id)
		}
	}
}

func (m *Mux) stream(id uint32) *Stream {
	s := &Stream{m: m, id: id, credit: window}
	s.cond = sync.NewCond(&s.mu)
	m.streams[id] = s
	return s
}

func (m *Mux) forget(id uint32) { m.mu.Lock(); delete(m.streams, id); m.mu.Unlock() }

// Open starts a stream. Only the side in the container does.
func (m *Mux) Open() (*Stream, error) {
	m.mu.Lock()
	m.next++
	s := m.stream(m.next)
	m.mu.Unlock()
	return s, m.send(fOpen, s.id, nil)
}

// Accept, Addr and Close make the other side a net.Listener.
func (m *Mux) Accept() (net.Conn, error) {
	select {
	case s := <-m.in:
		return s, nil
	case <-m.done:
		return nil, net.ErrClosed
	}
}

func (m *Mux) Addr() net.Addr { return addr{} }

func (m *Mux) Done() <-chan struct{} { return m.done }

func (m *Mux) Close() error {
	m.once.Do(func() {
		close(m.done)
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, s := range m.streams {
			s.mu.Lock()
			s.gone = true
			s.cond.Broadcast()
			s.mu.Unlock()
		}
	})
	return nil
}

type addr struct{}

func (addr) Network() string { return "revlock" }
func (addr) String() string  { return "container" }

type Stream struct {
	m      *Mux
	id     uint32
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	took   int
	credit int
	eof    bool
	ended  bool
	gone   bool
	until  time.Time
}

func (s *Stream) late() bool { return !s.until.IsZero() && !time.Now().Before(s.until) }

func (s *Stream) Read(p []byte) (int, error) {
	s.mu.Lock()
	for len(s.buf) == 0 {
		var err error
		switch {
		case s.eof:
			err = io.EOF
		case s.gone:
			err = net.ErrClosed
		case s.late():
			err = timeout{}
		}
		if err != nil {
			s.mu.Unlock()
			return 0, err
		}
		s.cond.Wait()
	}
	n := copy(p, s.buf)
	if s.buf = s.buf[n:]; len(s.buf) == 0 {
		s.buf = nil
	}
	s.took += n
	give := 0
	if s.took >= window/4 {
		give, s.took = s.took, 0
	}
	s.mu.Unlock()
	if give > 0 {
		s.m.send(fMore, s.id, binary.BigEndian.AppendUint32(nil, uint32(give)))
	}
	return n, nil
}

func (s *Stream) Write(p []byte) (int, error) {
	sent := 0
	for len(p) > 0 {
		s.mu.Lock()
		for s.credit == 0 && !s.gone && !s.ended {
			s.cond.Wait()
		}
		if s.gone || s.ended {
			s.mu.Unlock()
			return sent, net.ErrClosed
		}
		n := min(len(p), s.credit, maxLen)
		s.credit -= n
		s.mu.Unlock()
		if err := s.m.send(fData, s.id, p[:n]); err != nil {
			return sent, err
		}
		sent += n
		p = p[n:]
	}
	return sent, nil
}

func (s *Stream) CloseWrite() error {
	s.mu.Lock()
	was := s.ended || s.gone
	s.ended = true
	s.mu.Unlock()
	if was {
		return nil
	}
	return s.m.send(fEnd, s.id, nil)
}

func (s *Stream) Close() error {
	s.mu.Lock()
	was := s.gone
	s.gone = true
	s.cond.Broadcast()
	s.mu.Unlock()
	if was {
		return nil
	}
	s.m.forget(s.id)
	return s.m.send(fClose, s.id, nil)
}

func (s *Stream) LocalAddr() net.Addr              { return addr{} }
func (s *Stream) RemoteAddr() net.Addr             { return addr{} }
func (s *Stream) SetDeadline(t time.Time) error    { return s.SetReadDeadline(t) }
func (s *Stream) SetWriteDeadline(time.Time) error { return nil }

// The HTTP server stops a pending read this way before it hands a connection over.
func (s *Stream) SetReadDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.until = t
	s.cond.Broadcast()
	if d := time.Until(t); !t.IsZero() && d > 0 {
		time.AfterFunc(d, func() { s.mu.Lock(); s.cond.Broadcast(); s.mu.Unlock() })
	}
	return nil
}

type timeout struct{}

func (timeout) Error() string   { return "timed out" }
func (timeout) Timeout() bool   { return true }
func (timeout) Temporary() bool { return true }

type halfCloser interface{ CloseWrite() error }

// Pipe copies both ways until both sides are done.
func Pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	one := func(dst, src net.Conn) {
		defer wg.Done()
		_, err := io.Copy(dst, src)
		if h, ok := dst.(halfCloser); ok && err == nil {
			h.CloseWrite()
			return
		}
		dst.Close()
	}
	wg.Add(2)
	go one(a, b)
	one(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}

var ErrNotAllowed = errors.New("not on the list of allowed addresses")
