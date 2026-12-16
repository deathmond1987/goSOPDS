package torrent

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/proxy"
)

func TestParseSocks5ProxyURL(t *testing.T) {
	addr, auth, remoteDNS, err := parseSocks5ProxyURL("socks5://1.2.3.4:1080")
	if err != nil || addr != "1.2.3.4:1080" || auth != nil || remoteDNS {
		t.Fatalf("socks5://1.2.3.4:1080 = %q %v %v %v", addr, auth, remoteDNS, err)
	}
	addr, auth, remoteDNS, err = parseSocks5ProxyURL("socks5h://user:pass@example.com")
	if err != nil || addr != "example.com:1080" || !remoteDNS || auth == nil ||
		auth.User != "user" || auth.Password != "pass" {
		t.Fatalf("socks5h://user:pass@example.com = %q %v %v %v", addr, auth, remoteDNS, err)
	}
	addr, _, _, err = parseSocks5ProxyURL("socks5://[::1]:9050")
	if err != nil || addr != "[::1]:9050" {
		t.Fatalf("ipv6 addr = %q %v", addr, err)
	}
	for _, bad := range []string{"", "   ", "http://host:8080", "socks5://", "ftp://x:1"} {
		if _, _, _, err := parseSocks5ProxyURL(bad); err == nil {
			t.Errorf("parseSocks5ProxyURL(%q) = nil error, want error", bad)
		}
	}
	if _, _, _, err := parseSocks5ProxyURL("http://host:8080"); err == nil ||
		!strings.Contains(err.Error(), "unsupported proxy scheme") {
		t.Errorf("http scheme error = %v", err)
	}
}

type domainAddr struct {
	host string
	port int
}

func (d domainAddr) Network() string { return "udp" }
func (d domainAddr) String() string  { return net.JoinHostPort(d.host, strconv.Itoa(d.port)) }

type fakeSocksServer struct {
	t            *testing.T
	mu           sync.Mutex
	ln           net.Listener
	connsAddr    string
	conns        map[net.Conn]bool
	requireAuth  bool
	authUser     string
	authPass     string
	associateRep byte

	dstSeen    chan string
	domainSeen chan string
}

func newFakeSocksServer(t *testing.T) *fakeSocksServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSocksServer{
		t:          t,
		ln:         ln,
		connsAddr:  ln.Addr().String(),
		conns:      make(map[net.Conn]bool),
		dstSeen:    make(chan string, 16),
		domainSeen: make(chan string, 16),
	}
	go s.acceptLoop()
	t.Cleanup(func() {
		s.mu.Lock()
		cur := s.ln
		s.mu.Unlock()
		if cur != nil {
			cur.Close()
		}
	})
	return s
}

func (s *fakeSocksServer) Addr() string { return s.ln.Addr().String() }

// Kill имитирует падение прокси: закрывает listener и все живые ctrl-соединения,
// из-за чего туннель у клиента обрывается.
func (s *fakeSocksServer) Kill() {
	s.mu.Lock()
	ln := s.ln
	s.ln = nil
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.conns = make(map[net.Conn]bool)
	s.mu.Unlock()
	ln.Close()
	for _, c := range conns {
		c.Close()
	}
}

// Revive поднимает прокси заново на том же адресе.
func (s *fakeSocksServer) Revive(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	if s.ln != nil {
		s.mu.Unlock()
		return
	}
	addr := s.connsAddr
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.mu.Unlock()
		t.Fatalf("revive listener on %s: %v", addr, err)
	}
	s.ln = ln
	s.mu.Unlock()
	go s.acceptLoop()
}

func (s *fakeSocksServer) acceptLoop() {
	for {
		s.mu.Lock()
		ln := s.ln
		s.mu.Unlock()
		if ln == nil {
			return
		}
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[c] = true
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *fakeSocksServer) serve(c net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		c.Close()
	}()
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil {
		return
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	offersAuth := false
	for _, m := range methods {
		if m == 0x02 {
			offersAuth = true
		}
	}
	if s.requireAuth && !offersAuth {
		c.Write([]byte{0x05, 0xFF})
		return
	}
	if s.requireAuth {
		c.Write([]byte{0x05, 0x02})
		ver := make([]byte, 1)
		if _, err := io.ReadFull(c, ver); err != nil {
			return
		}
		ub := make([]byte, 1)
		if _, err := io.ReadFull(c, ub); err != nil {
			return
		}
		user := make([]byte, ub[0])
		if _, err := io.ReadFull(c, user); err != nil {
			return
		}
		pl := make([]byte, 1)
		if _, err := io.ReadFull(c, pl); err != nil {
			return
		}
		pass := make([]byte, pl[0])
		if _, err := io.ReadFull(c, pass); err != nil {
			return
		}
		status := byte(1)
		if string(user) == s.authUser && string(pass) == s.authPass {
			status = 0
		}
		c.Write([]byte{0x01, status})
		if status != 0 {
			return
		}
	} else {
		c.Write([]byte{0x05, 0x00})
	}
	req := make([]byte, 10)
	if _, err := io.ReadFull(c, req); err != nil {
		return
	}
	if req[1] != 0x03 {
		return
	}
	if s.associateRep != 0 {
		c.Write([]byte{0x05, s.associateRep, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	resp := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x1A, 0xE1}
	if _, err := c.Write(resp); err != nil {
		return
	}
	buf := make([]byte, 2048)
	for {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(c, hdr); err != nil {
			return
		}
		var dst string
		switch hdr[3] {
		case 0x01:
			b := make([]byte, 4)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			dst = net.IP(b).String()
		case 0x03:
			lb := make([]byte, 1)
			if _, err := io.ReadFull(c, lb); err != nil {
				return
			}
			name := make([]byte, lb[0])
			if _, err := io.ReadFull(c, name); err != nil {
				return
			}
			dst = string(name)
			select {
			case s.domainSeen <- dst:
			default:
			}
		case 0x04:
			b := make([]byte, 16)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			dst = net.IP(b).String()
		default:
			return
		}
		pb := make([]byte, 2)
		if _, err := io.ReadFull(c, pb); err != nil {
			return
		}
		port := binary.BigEndian.Uint16(pb)
		payload, err := c.Read(buf)
		if err != nil {
			return
		}
		select {
		case s.dstSeen <- net.JoinHostPort(dst, strconv.Itoa(int(port))):
		default:
		}
		echo := []byte{0, 0, 0, 0x01, 1, 2, 3, 4, byte(port >> 8), byte(port)}
		echo = append(echo, buf[:payload]...)
		if _, err := c.Write(echo); err != nil {
			return
		}
	}
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestSocksUDPConnRoundTrip(t *testing.T) {
	srv := newFakeSocksServer(t)
	pc, err := newSocksUDPConn(testCtx(t), srv.Addr(), nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if got := pc.LocalAddr().String(); got != "127.0.0.1:6881" {
		t.Errorf("LocalAddr = %q, want 127.0.0.1:6881", got)
	}
	dst := &net.UDPAddr{IP: net.ParseIP("9.9.9.9"), Port: 4000}
	if n, err := pc.WriteTo([]byte("ping"), dst); err != nil || n != 4 {
		t.Fatalf("WriteTo = %d, %v", n, err)
	}
	select {
	case got := <-srv.dstSeen:
		if got != "9.9.9.9:4000" {
			t.Errorf("server saw dst %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the datagram")
	}
	buf := make([]byte, 512)
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, addr, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != "ping" {
		t.Errorf("payload = %q, want ping", buf[:n])
	}
	if addr.String() != "1.2.3.4:4000" {
		t.Errorf("reply addr = %q, want 1.2.3.4:4000", addr.String())
	}
	if err := pc.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := pc.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}

func TestSocksUDPConnRemoteDNS(t *testing.T) {
	srv := newFakeSocksServer(t)
	pc, err := newSocksUDPConn(testCtx(t), srv.Addr(), nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.WriteTo([]byte("q"), domainAddr{host: "example.invalid", port: 53}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-srv.domainSeen:
		if got != "example.invalid" {
			t.Errorf("server saw domain %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the domain header")
	}
}

func TestSocksUDPConnLocalDNSFailsForDomain(t *testing.T) {
	srv := newFakeSocksServer(t)
	pc, err := newSocksUDPConn(testCtx(t), srv.Addr(), nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := pc.WriteTo([]byte("q"), domainAddr{host: "example.invalid", port: 53}); err == nil {
		t.Fatal("WriteTo with unresolvable domain and local DNS = nil error, want error")
	}
}

func TestSocksUDPConnAuth(t *testing.T) {
	srv := newFakeSocksServer(t)
	srv.requireAuth = true
	srv.authUser = "u"
	srv.authPass = "p"
	if _, err := newSocksUDPConn(testCtx(t), srv.Addr(), nil, false, nil); err == nil {
		t.Fatal("no credentials against auth server = nil error, want error")
	}
	wrong := &proxy.Auth{User: "u", Password: "x"}
	if _, err := newSocksUDPConn(testCtx(t), srv.Addr(), wrong, false, nil); err == nil ||
		!strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("wrong credentials error = %v", err)
	}
	good := &proxy.Auth{User: "u", Password: "p"}
	pc, err := newSocksUDPConn(testCtx(t), srv.Addr(), good, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	pc.Close()
}

func TestSocksUDPConnAssociateRejected(t *testing.T) {
	srv := newFakeSocksServer(t)
	srv.associateRep = 0x01
	_, err := newSocksUDPConn(testCtx(t), srv.Addr(), nil, false, nil)
	if err == nil || !strings.Contains(err.Error(), "UDP associate rejected") {
		t.Fatalf("associate rejected error = %v", err)
	}
}

func TestSocksUDPConnDialFailure(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if _, err := newSocksUDPConn(testCtx(t), ln.Addr().String(), nil, false, nil); err == nil {
		t.Fatal("dial failure = nil error, want error")
	}
}

// TestSocksUDPConnRestoredAfterProxyRestart имитирует рестарт прокси: туннель
// рвётся, следующее чтение прозрачно пересоздаёт ctrl и выполняет повторный
// ASSOCIATE, после чего датаграммы снова ходят.
func TestSocksUDPConnRestoredAfterProxyRestart(t *testing.T) {
	srv := newFakeSocksServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pc, err := newSocksUDPConn(ctx, srv.Addr(), nil, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	dst := &net.UDPAddr{IP: net.ParseIP("9.9.9.9"), Port: 4000}
	if _, err := pc.WriteTo([]byte("ping"), dst); err != nil {
		t.Fatal(err)
	}
	select {
	case <-srv.dstSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the pre-restart datagram")
	}
	buf := make([]byte, 512)
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := pc.ReadFrom(buf); err != nil {
		t.Fatalf("pre-restart round trip: %v", err)
	}

	srv.Kill()
	srv.Revive(t)

	// Чтение попадает в мёртвый ctrl, пересоздаёт туннель и уже на новом ctrl
	// ждёт пакет до дедлайна: ошибка здесь ожидаема, туннель должен ожить.
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := pc.ReadFrom(buf); err == nil {
		t.Fatal("read across the dead tunnel = nil error, want deadline exceeded")
	}
	if _, err := pc.WriteTo([]byte("ping2"), dst); err != nil {
		t.Fatalf("WriteTo after restore: %v", err)
	}
	select {
	case got := <-srv.dstSeen:
		if got != "9.9.9.9:4000" {
			t.Errorf("server saw dst %q after restore", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server never saw the post-restore datagram")
	}
	pc.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, addr, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom after restore: %v", err)
	}
	if string(buf[:n]) != "ping2" {
		t.Errorf("payload = %q, want ping2", buf[:n])
	}
	if addr.String() != "1.2.3.4:4000" {
		t.Errorf("reply addr = %q, want 1.2.3.4:4000", addr.String())
	}
}
