package torrent

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/proxy"
)

const socksHandshakeTimeout = 15 * time.Second

func parseSocks5ProxyURL(raw string) (addr string, auth *proxy.Auth, remoteDNS bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, false, errors.New("proxy url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", nil, false, fmt.Errorf("parse proxy url: %w", err)
	}
	switch u.Scheme {
	case "socks5":
	case "socks5h":
		remoteDNS = true
	default:
		return "", nil, false, fmt.Errorf("unsupported proxy scheme %q: torrents need socks5 or socks5h", u.Scheme)
	}
	if u.Hostname() == "" {
		return "", nil, false, errors.New("proxy host is empty")
	}
	port := u.Port()
	if port == "" {
		port = "1080"
	}
	if u.User != nil {
		auth = &proxy.Auth{User: u.User.Username()}
		if p, ok := u.User.Password(); ok {
			auth.Password = p
		}
	}
	return net.JoinHostPort(u.Hostname(), port), auth, remoteDNS, nil
}

type socksUDPConn struct {
	auth      *proxy.Auth
	remoteDNS bool

	ctrl net.Conn

	readMu  sync.Mutex
	writeMu sync.Mutex

	mu     sync.Mutex
	relay  net.Addr
	closed bool
}

func newSocksUDPConn(ctx context.Context, proxyAddr string, auth *proxy.Auth, remoteDNS bool) (net.PacketConn, error) {
	d := &net.Dialer{Timeout: socksHandshakeTimeout}
	ctrl, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("dial socks5 proxy: %w", err)
	}
	c := &socksUDPConn{auth: auth, remoteDNS: remoteDNS, ctrl: ctrl}
	if err := c.udpAssociate(); err != nil {
		ctrl.Close()
		return nil, err
	}
	return c, nil
}

func (c *socksUDPConn) udpAssociate() error {
	ctrl := c.ctrl
	if err := ctrl.SetDeadline(time.Now().Add(socksHandshakeTimeout)); err != nil {
		return err
	}
	defer ctrl.SetDeadline(time.Time{})
	methods := []byte{0x00}
	if c.auth != nil {
		methods = []byte{0x00, 0x02}
	}
	buf := make([]byte, 0, 2+len(methods))
	buf = append(buf, 0x05, byte(len(methods)))
	buf = append(buf, methods...)
	if err := writeAll(ctrl, buf); err != nil {
		return fmt.Errorf("socks5 greeting: %w", err)
	}
	resp := make([]byte, 2)
	if err := readAll(ctrl, resp); err != nil {
		return fmt.Errorf("socks5 greeting reply: %w", err)
	}
	if resp[0] != 0x05 {
		return fmt.Errorf("socks5: unexpected version %d in greeting reply", resp[0])
	}
	switch resp[1] {
	case 0x00:
	case 0x02:
		if c.auth == nil {
			return errors.New("socks5: server requires authentication but no credentials given")
		}
		ab := make([]byte, 0, 2+len(c.auth.User)+1+len(c.auth.Password))
		ab = append(ab, 0x01, byte(len(c.auth.User)))
		ab = append(ab, c.auth.User...)
		ab = append(ab, byte(len(c.auth.Password)))
		ab = append(ab, c.auth.Password...)
		if err := writeAll(ctrl, ab); err != nil {
			return fmt.Errorf("socks5 auth: %w", err)
		}
		ar := make([]byte, 2)
		if err := readAll(ctrl, ar); err != nil {
			return fmt.Errorf("socks5 auth reply: %w", err)
		}
		if ar[0] != 0x01 || ar[1] != 0x00 {
			return fmt.Errorf("socks5: authentication failed (status %d)", ar[1])
		}
	default:
		return fmt.Errorf("socks5: unacceptable auth method %d", resp[1])
	}
	req := []byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if err := writeAll(ctrl, req); err != nil {
		return fmt.Errorf("socks5 associate request: %w", err)
	}
	head := make([]byte, 4)
	if err := readAll(ctrl, head); err != nil {
		return fmt.Errorf("socks5 associate reply: %w", err)
	}
	if head[0] != 0x05 {
		return fmt.Errorf("socks5: unexpected version %d in associate reply", head[0])
	}
	if head[1] != 0x00 {
		return fmt.Errorf("socks5: UDP associate rejected (status %d)", head[1])
	}
	ip, err := readSocksAddr(ctrl, head[3])
	if err != nil {
		return err
	}
	pb := make([]byte, 2)
	if err := readAll(ctrl, pb); err != nil {
		return fmt.Errorf("socks5 associate relay port: %w", err)
	}
	c.relay = &net.UDPAddr{IP: ip, Port: int(binary.BigEndian.Uint16(pb))}
	return nil
}

func readSocksAddr(r io.Reader, atyp byte) (net.IP, error) {
	switch atyp {
	case 0x01:
		b := make([]byte, 4)
		if err := readAll(r, b); err != nil {
			return nil, err
		}
		return net.IP(b), nil
	case 0x03:
		lb := make([]byte, 1)
		if err := readAll(r, lb); err != nil {
			return nil, err
		}
		name := make([]byte, lb[0])
		if err := readAll(r, name); err != nil {
			return nil, err
		}
		if ip := net.ParseIP(string(name)); ip != nil {
			return ip, nil
		}
		ips, err := net.ResolveIPAddr("ip", string(name))
		if err != nil {
			return nil, fmt.Errorf("resolve relay host %q: %w", name, err)
		}
		return ips.IP, nil
	case 0x04:
		b := make([]byte, 16)
		if err := readAll(r, b); err != nil {
			return nil, err
		}
		return net.IP(b), nil
	default:
		return nil, fmt.Errorf("socks5: unexpected address type %d", atyp)
	}
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func readAll(r io.Reader, b []byte) error {
	_, err := io.ReadFull(r, b)
	return err
}

func (c *socksUDPConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	hdr, err := c.headerFor(addr)
	if err != nil {
		return 0, err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return 0, net.ErrClosed
	}
	out := make([]byte, 0, len(hdr)+len(p))
	out = append(out, hdr...)
	out = append(out, p...)
	if _, err := c.ctrl.Write(out); err != nil {
		return 0, fmt.Errorf("socks5 udp write: %w", err)
	}
	return len(p), nil
}

func (c *socksUDPConn) headerFor(addr net.Addr) ([]byte, error) {
	host, portStr, err := net.SplitHostPort(addr.String())
	if err != nil {
		return nil, fmt.Errorf("socks5 udp: bad peer address %q: %w", addr.String(), err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("socks5 udp: bad port in %q", addr.String())
	}
	if ip := net.ParseIP(host); ip == nil && !c.remoteDNS {
		ips, rerr := net.ResolveIPAddr("ip", host)
		if rerr != nil {
			return nil, fmt.Errorf("socks5 udp: resolve %q: %w", host, rerr)
		}
		host = ips.IP.String()
	}
	hdr := []byte{0, 0, 0}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			hdr = append(hdr, 0x01)
			hdr = append(hdr, v4...)
		} else {
			hdr = append(hdr, 0x04)
			hdr = append(hdr, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, fmt.Errorf("socks5 udp: domain %q too long", host)
		}
		hdr = append(hdr, 0x03, byte(len(host)))
		hdr = append(hdr, host...)
	}
	hdr = append(hdr, byte(port>>8), byte(port))
	return hdr, nil
}

func (c *socksUDPConn) ReadFrom(b []byte) (int, net.Addr, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return 0, nil, net.ErrClosed
	}
	head := make([]byte, 4)
	if err := readAll(c.ctrl, head); err != nil {
		return 0, nil, fmt.Errorf("socks5 udp read: %w", err)
	}
	ip, err := readSocksAddr(c.ctrl, head[3])
	if err != nil {
		return 0, nil, err
	}
	pb := make([]byte, 2)
	if err := readAll(c.ctrl, pb); err != nil {
		return 0, nil, fmt.Errorf("socks5 udp read port: %w", err)
	}
	// The RFC 1928 datagram header carries no length: one relayed datagram is
	// expected to arrive as one stream read, as with every SOCKS5 UDP client.
	n, err := c.ctrl.Read(b)
	if err != nil {
		return n, nil, fmt.Errorf("socks5 udp read payload: %w", err)
	}
	return n, &net.UDPAddr{IP: ip, Port: int(binary.BigEndian.Uint16(pb))}, nil
}

func (c *socksUDPConn) LocalAddr() net.Addr {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.relay == nil {
		return &net.UDPAddr{}
	}
	return c.relay
}

func (c *socksUDPConn) SetDeadline(t time.Time) error {
	return c.ctrl.SetDeadline(t)
}

func (c *socksUDPConn) SetReadDeadline(t time.Time) error {
	return c.ctrl.SetReadDeadline(t)
}

func (c *socksUDPConn) SetWriteDeadline(t time.Time) error {
	return c.ctrl.SetWriteDeadline(t)
}

func (c *socksUDPConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.ctrl.Close()
}
