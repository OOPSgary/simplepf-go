package main

import (
	"io"
	"net"
	"testing"
)

func roundTrip(t *testing.T, src, dst *net.TCPAddr) {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		a.Write(buildProxyV2(src, dst))
		a.Write([]byte("hello"))
	}()
	pc, err := readProxyV2(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := pc.RemoteAddr().String(); got != src.String() {
		t.Fatalf("remote: got %s want %s", got, src)
	}
	if got := pc.LocalAddr().String(); got != dst.String() {
		t.Fatalf("local: got %s want %s", got, dst)
	}
	payload := make([]byte, 5)
	if _, err := io.ReadFull(pc, payload); err != nil || string(payload) != "hello" {
		t.Fatalf("payload after header lost: %q %v", payload, err)
	}
}

func TestProxyV2IPv4(t *testing.T) {
	roundTrip(t,
		&net.TCPAddr{IP: net.ParseIP("1.2.3.4"), Port: 51234},
		&net.TCPAddr{IP: net.ParseIP("5.6.7.8"), Port: 443})
}

func TestProxyV2IPv6(t *testing.T) {
	roundTrip(t,
		&net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 1000},
		&net.TCPAddr{IP: net.ParseIP("2001:db8::2"), Port: 2000})
}

func TestProxyV2MixedFamily(t *testing.T) {
	src := &net.TCPAddr{IP: net.ParseIP("1.2.3.4"), Port: 1}
	dst := &net.TCPAddr{IP: net.ParseIP("2001:db8::2"), Port: 2}
	a, b := net.Pipe()
	defer a.Close()
	go a.Write(buildProxyV2(src, dst))
	pc, err := readProxyV2(b)
	if err != nil {
		t.Fatal(err)
	}
	if !pc.RemoteAddr().(*net.TCPAddr).IP.Equal(src.IP) {
		t.Fatalf("got %s", pc.RemoteAddr())
	}
}

func TestProxyV2BadSignature(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go a.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	if _, err := readProxyV2(b); err == nil {
		t.Fatal("expected error for non-PROXY data")
	}
}

func TestProxyV2Local(t *testing.T) {
	hdr := append(append([]byte{}, ppV2Signature...), 0x20, 0x00, 0x00, 0x00)
	a, b := net.Pipe()
	defer a.Close()
	go a.Write(hdr)
	pc, err := readProxyV2(b)
	if err != nil {
		t.Fatal(err)
	}
	if pc != b {
		t.Fatal("LOCAL should keep the original conn")
	}
}
