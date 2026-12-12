package main

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

func TestPPConnUnwrapPreservesTCPConn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	src := &net.TCPAddr{IP: net.ParseIP("198.51.100.10"), Port: 43210}
	dst := &net.TCPAddr{IP: net.ParseIP("203.0.113.20"), Port: 25565}

	errCh := make(chan error, 1)
	go func() {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			errCh <- err
			return
		}
		defer c.Close()
		if _, err := c.Write(buildProxyV2(src, dst)); err != nil {
			errCh <- err
			return
		}
		_, err = c.Write([]byte("ping"))
		errCh <- err
	}()

	srvConn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer srvConn.Close()

	pc, err := readProxyV2(srvConn)
	if err != nil {
		t.Fatal(err)
	}
	if pc.RemoteAddr().String() != src.String() {
		t.Fatalf("remote addr: got %s want %s", pc.RemoteAddr(), src)
	}
	raw := unwrapConn(pc)
	if raw != srvConn {
		t.Fatalf("unwrapConn did not return original conn: got %T", raw)
	}
	if _, ok := raw.(*net.TCPConn); !ok {
		t.Fatalf("expected unwrapped *net.TCPConn for splice(2), got %T", raw)
	}

	buf := make([]byte, 4)
	if _, err := io.ReadFull(raw, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("unexpected payload: %q err=%v", buf, err)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
}

func TestRelayTCPHalfClose(t *testing.T) {
	// Upstream echo-after-EOF server: reads until client EOF, then writes response.
	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upLn.Close()

	go func() {
		c, err := upLn.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		data, err := io.ReadAll(c)
		if err != nil {
			return
		}
		_, _ = c.Write(append([]byte("echo:"), data...))
	}()

	// Proxy listener using relayTCP directly on raw *net.TCPConn.
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()

	go func() {
		client, err := proxyLn.Accept()
		if err != nil {
			return
		}
		defer client.Close()
		tuneTCPConn(client)
		remote, err := net.Dial("tcp", upLn.Addr().String())
		if err != nil {
			return
		}
		defer remote.Close()
		tuneTCPConn(remote)
		relayTCP(client, remote)
	}()

	conn, err := net.Dial("tcp", proxyLn.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tc := conn.(*net.TCPConn)

	payload := bytes.Repeat([]byte("A"), 64*1024)
	if _, err := tc.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tc.CloseWrite(); err != nil {
		t.Fatal(err)
	}

	resp, err := io.ReadAll(tc)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte("echo:"), payload...)
	if !bytes.Equal(resp, want) {
		t.Fatalf("response mismatch: got %d bytes want %d bytes", len(resp), len(want))
	}
}

func TestHandleUDPForwardAndIdleTimeout(t *testing.T) {
	oldTimeout := udpIdleTimeout
	udpIdleTimeout = 200 * time.Millisecond
	t.Cleanup(func() { udpIdleTimeout = oldTimeout })

	oldOutbound := *outboundIP
	*outboundIP = "127.0.0.1"
	t.Cleanup(func() { *outboundIP = oldOutbound })

	// Upstream UDP echo server.
	upConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer upConn.Close()

	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := upConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = upConn.WriteToUDP(buf[:n], addr)
		}
	}()

	proxyConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer proxyConn.Close()

	svc := &service{TargetAddress: []string{upConn.LocalAddr().String()}}
	go svc.handleUDP(proxyConn)

	client, err := net.DialUDP("udp", nil, proxyConn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	for _, msg := range []string{"first-cold-path", "second-hot-path", "third-hot-path"} {
		if _, err := client.Write([]byte(msg)); err != nil {
			t.Fatal(err)
		}
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 256)
		n, err := client.Read(buf)
		if err != nil {
			t.Fatalf("read %q failed: %v", msg, err)
		}
		if string(buf[:n]) != msg {
			t.Fatalf("got %q want %q", string(buf[:n]), msg)
		}
	}

	// Wait past idle timeout and verify a fresh session still works cleanly.
	time.Sleep(350 * time.Millisecond)
	if _, err := client.Write([]byte("after-timeout")); err != nil {
		t.Fatal(err)
	}
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatalf("read after idle timeout failed: %v", err)
	}
	if string(buf[:n]) != "after-timeout" {
		t.Fatalf("got %q want %q", string(buf[:n]), "after-timeout")
	}
}
