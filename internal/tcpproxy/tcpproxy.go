// Package tcpproxy puts a proxy in front of a test server, to simulate its failures.
package tcpproxy

import (
	"io"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type mode uint8

const (
	forward mode = iota
	refuse
	hang
)

// Proxy forwards connections to a server until it is told to fail.
type Proxy struct {
	target   string
	addr     string
	mu       sync.Mutex
	mode     mode
	listener net.Listener
	conns    []net.Conn
	accepted int
}

// New starts a proxy to the target address, which ends with the test.
func New(t testing.TB, target string) *Proxy {
	t.Helper()

	p := &Proxy{target: target, addr: "127.0.0.1:0"}
	require.NoError(t, p.listen())
	p.addr = p.listener.Addr().String()
	t.Cleanup(p.Refuse)

	return p
}

// Addr returns the address of the proxy, which does not change.
func (p *Proxy) Addr() string { return p.addr }

// Accepted returns how many connections were accepted.
func (p *Proxy) Accepted() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.accepted
}

// Refuse drops the connections and refuses new ones.
func (p *Proxy) Refuse() { p.change(refuse) }

// Hang drops the connections and accepts new ones, but never answers.
func (p *Proxy) Hang(t testing.TB) {
	t.Helper()
	p.change(hang)
	require.NoError(t, p.listen())
}

// Restore forwards the connections again.
func (p *Proxy) Restore(t testing.TB) {
	t.Helper()
	p.change(forward)
	require.NoError(t, p.listen())
}

func (p *Proxy) change(mode mode) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.mode = mode
	_ = p.listener.Close()
	for _, conn := range p.conns {
		_ = conn.Close()
	}
	p.conns = nil
}

func (p *Proxy) listen() error {
	listener, err := net.Listen("tcp", p.addr)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.listener = listener
	go p.accept(listener)

	return nil
}

func (p *Proxy) accept(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		p.handle(listener, conn)
	}
}

func (p *Proxy) handle(listener net.Listener, conn net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if listener != p.listener || p.mode == refuse {
		_ = conn.Close()
		return
	}

	p.accepted++
	p.conns = append(p.conns, conn)
	if p.mode == hang {
		return
	}

	target, err := net.Dial("tcp", p.target)
	if err != nil {
		_ = conn.Close()
		return
	}
	p.conns = append(p.conns, target)
	go func() { _, _ = io.Copy(target, conn) }()
	go func() { _, _ = io.Copy(conn, target) }()
}
