package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// PROXY protocol v2 implementation (TCP only).
// Spec: https://www.haproxy.org/download/2.9/doc/proxy-protocol.txt

var ppV2Signature = []byte{0x0D, 0x0A, 0x0D, 0x0A, 0x00, 0x0D, 0x0A, 0x51, 0x55, 0x49, 0x54, 0x0A}

const (
	ppCmdLocal = 0x0
	ppCmdProxy = 0x1

	ppAFUnspec = 0x0
	ppAFInet   = 0x1
	ppAFInet6  = 0x2
	ppAFUnix   = 0x3

	ppProtoStream = 0x1

	ppHeaderTimeout = 5 * time.Second
)

// ppConn wraps an accepted connection whose real client/destination addresses
// came from a PROXY protocol header.
type ppConn struct {
	net.Conn
	remote net.Addr
	local  net.Addr
}

func (c *ppConn) RemoteAddr() net.Addr { return c.remote }
func (c *ppConn) LocalAddr() net.Addr  { return c.local }
func (c *ppConn) Unwrap() net.Conn     { return c.Conn }

// unwrapConn peels wrapper layers (such as *ppConn) to recover the underlying
// net.Conn (typically *net.TCPConn) so io.Copy can use Linux splice(2) zero-copy.
func unwrapConn(c net.Conn) net.Conn {
	type unwrapper interface{ Unwrap() net.Conn }
	for {
		u, ok := c.(unwrapper)
		if !ok {
			return c
		}
		c = u.Unwrap()
	}
}

// readProxyV2 reads exactly one PROXY v2 header from conn (no over-read) and
// returns a conn whose RemoteAddr/LocalAddr reflect the header. A LOCAL command
// or an unsupported address family keeps the real socket addresses.
func readProxyV2(conn net.Conn) (net.Conn, error) {
	conn.SetReadDeadline(time.Now().Add(ppHeaderTimeout))
	defer conn.SetReadDeadline(time.Time{})

	hdr := make([]byte, 16)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, fmt.Errorf("proxy v2: read header: %w", err)
	}
	if !bytes.Equal(hdr[:12], ppV2Signature) {
		return nil, errors.New("proxy v2: bad signature")
	}
	if hdr[12]>>4 != 0x2 {
		return nil, fmt.Errorf("proxy v2: unsupported version %d", hdr[12]>>4)
	}
	cmd := hdr[12] & 0x0F
	fam := hdr[13] >> 4
	length := int(binary.BigEndian.Uint16(hdr[14:16]))

	body := make([]byte, length)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, fmt.Errorf("proxy v2: read body: %w", err)
	}

	switch cmd {
	case ppCmdLocal:
		return conn, nil
	case ppCmdProxy:
	default:
		return nil, fmt.Errorf("proxy v2: unknown command %d", cmd)
	}

	var src, dst *net.TCPAddr
	switch fam {
	case ppAFInet:
		if length < 12 {
			return nil, errors.New("proxy v2: short INET address block")
		}
		src = &net.TCPAddr{IP: net.IP(append([]byte(nil), body[0:4]...)), Port: int(binary.BigEndian.Uint16(body[8:10]))}
		dst = &net.TCPAddr{IP: net.IP(append([]byte(nil), body[4:8]...)), Port: int(binary.BigEndian.Uint16(body[10:12]))}
	case ppAFInet6:
		if length < 36 {
			return nil, errors.New("proxy v2: short INET6 address block")
		}
		src = &net.TCPAddr{IP: net.IP(append([]byte(nil), body[0:16]...)), Port: int(binary.BigEndian.Uint16(body[32:34]))}
		dst = &net.TCPAddr{IP: net.IP(append([]byte(nil), body[16:32]...)), Port: int(binary.BigEndian.Uint16(body[34:36]))}
	default:
		// UNSPEC / UNIX: nothing usable, keep socket addresses.
		return conn, nil
	}
	return &ppConn{Conn: conn, remote: src, local: dst}, nil
}

// buildProxyV2 builds a PROXY v2 header carrying src -> dst.
func buildProxyV2(src, dst net.Addr) []byte {
	buf := make([]byte, 16, 16+36)
	copy(buf, ppV2Signature)
	buf[12] = 0x20 | ppCmdProxy

	s, ok1 := src.(*net.TCPAddr)
	d, ok2 := dst.(*net.TCPAddr)
	if !ok1 || !ok2 {
		buf[13] = ppAFUnspec<<4 | 0x0
		return buf
	}

	s4, d4 := s.IP.To4(), d.IP.To4()
	if s4 != nil && d4 != nil {
		buf[13] = ppAFInet<<4 | ppProtoStream
		buf = append(buf, s4...)
		buf = append(buf, d4...)
	} else {
		buf[13] = ppAFInet6<<4 | ppProtoStream
		buf = append(buf, s.IP.To16()...)
		buf = append(buf, d.IP.To16()...)
	}
	buf = binary.BigEndian.AppendUint16(buf, uint16(s.Port))
	buf = binary.BigEndian.AppendUint16(buf, uint16(d.Port))
	binary.BigEndian.PutUint16(buf[14:16], uint16(len(buf)-16))
	return buf
}
