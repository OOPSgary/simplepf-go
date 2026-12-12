package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	tcpDialTimeout      = 10 * time.Second
	tcpKeepAlivePeriod  = 30 * time.Second
	tcpHalfCloseTimeout = 5 * time.Second
)

var udpIdleTimeout = 60 * time.Second

var outboundIP = flag.String("o", "::", "outboundip")
var multipathTCP = flag.Bool("m", false, "mptcp")
var protocol = flag.String("p", "tcp", "protocol: tcp, udp, or hybrid")
var proxyIn = flag.Bool("ppin", false, "require PROXY protocol v2 header on incoming TCP connections (listen side)")
var proxyOut = flag.Bool("ppout", false, "send PROXY protocol v2 header with client address to TCP target (dial side)")

func main() {
	var (
		services serviceList
	)
	flag.Var(&services, "L", ":ListenPort/IP:Port+IP:Port")
	flag.Parse()
	if len(services) == 0 {
		flag.PrintDefaults()
		os.Exit(1)
	}
	// Set protocol for all services
	for _, svc := range services {
		svc.Protocol = *protocol
	}
	if err := services.Run(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	signalChan := make(chan os.Signal, 1)
	signal.Notify(signalChan, syscall.SIGHUP, os.Interrupt)
	for s := range signalChan {
		if s == os.Interrupt || s == os.Kill {
			return
		}
	}
}

type serviceList []*service

func (l *serviceList) String() string {
	s := ""
	for i := range *l {
		s = fmt.Sprintf("%s\nl:%d,targets:%s", s, (*l)[i].ListenPort, (*l)[i].TargetAddress)
	}
	return s
}
func (l *serviceList) Set(value string) error {
	lt := strings.SplitN(value, "/", 2)
	if len(lt) != 2 {
		return fmt.Errorf("fail to parse flag: %s", value)
	}
	listenPort, err := strconv.Atoi(lt[0][1:])
	if err != nil {
		return err
	}
	targetAddress := strings.Split(lt[1], "+")
	if len(targetAddress) == 0 {
		return fmt.Errorf("fail to parse flag: %s", value)
	}
	*l = append(*l, &service{
		ListenPort:    listenPort,
		TargetAddress: targetAddress,
	})
	return nil
}
func (l serviceList) Run() error {
	for _, svc := range l {
		go func(s *service) {
			if err := s.Serve(); err != nil {
				fmt.Println(err)
			}
		}(svc)
	}
	return nil
}

type service struct {
	ListenPort    int
	TargetAddress []string
	Protocol      string
}

func (s *service) Serve() error {
	// Default to tcp if protocol not set
	if s.Protocol == "" {
		s.Protocol = "tcp"
	}

	if s.Protocol == "udp" {
		return s.ServeUDP()
	} else if s.Protocol == "hybrid" {
		return s.ServeHybrid()
	}
	return s.ServeTCP()
}

func (s *service) ServeTCP() error {
	lisconf := &net.ListenConfig{}
	if runtime.GOOS == "linux" {
		lisconf.SetMultipathTCP(*multipathTCP)
	}
	Listener, err := lisconf.Listen(context.Background(), "tcp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	go func(Listener net.Listener) {
		for {
			conn, err := Listener.Accept()
			if err != nil {
				fmt.Println(err)
				continue
			}
			go s.handleTCP(conn)
		}
	}(Listener)
	fmt.Printf("TCP listening on %s\n", Listener.Addr())
	return nil
}

func (s *service) ServeHybrid() error {
	// Start TCP listener
	lisconf := &net.ListenConfig{}
	if runtime.GOOS == "linux" {
		lisconf.SetMultipathTCP(*multipathTCP)
	}
	Listener, err := lisconf.Listen(context.Background(), "tcp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	go func(Listener net.Listener) {
		for {
			conn, err := Listener.Accept()
			if err != nil {
				fmt.Println(err)
				continue
			}
			go s.handleTCP(conn)
		}
	}(Listener)
	fmt.Printf("TCP listening on %s (hybrid mode)\n", Listener.Addr())

	// Start UDP listener
	udpAddr, err := net.ResolveUDPAddr("udp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	udpConn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		log.Fatal(err)
	}
	go func(conn *net.UDPConn) {
		s.handleUDP(conn)
	}(udpConn)
	fmt.Printf("UDP listening on %s (hybrid mode)\n", udpConn.LocalAddr())
	return nil
}

func (s *service) ServeUDP() error {
	udpAddr, err := net.ResolveUDPAddr("udp", "[::]:"+fmt.Sprint(s.ListenPort))
	if err != nil {
		log.Fatal(err)
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		log.Fatal(err)
	}

	go func(conn *net.UDPConn) {
		s.handleUDP(conn)
	}(conn)

	fmt.Printf("UDP listening on %s\n", conn.LocalAddr())
	return nil
}

type udpSession struct {
	conn       *net.UDPConn
	lastActive atomic.Int64
}

func (u *udpSession) touch() {
	u.lastActive.Store(time.Now().UnixNano())
}

func (s *service) handleUDP(conn *net.UDPConn) {
	buffer := make([]byte, 65535)
	sessionMap := make(map[string]*udpSession)
	var sessionMutex sync.RWMutex

	removeSession := func(key string, target *udpSession) {
		sessionMutex.Lock()
		if sessionMap[key] == target {
			delete(sessionMap, key)
		}
		sessionMutex.Unlock()
		target.conn.Close()
	}

	for {
		n, remoteAddr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			fmt.Println(err)
			continue
		}

		key := remoteAddr.String()
		sessionMutex.RLock()
		session, exists := sessionMap[key]
		sessionMutex.RUnlock()

		// Hot path: forward directly without per-packet allocation or goroutine spawn.
		if exists {
			session.touch()
			if _, err := session.conn.Write(buffer[:n]); err != nil {
				fmt.Printf("Error sending to target: %v\n", err)
				removeSession(key, session)
			}
			continue
		}

		// Cold path: copy payload once and establish upstream session asynchronously.
		data := make([]byte, n)
		copy(data, buffer[:n])

		go func(data []byte, remoteAddr *net.UDPAddr, key string) {
			targetAddr := s.TargetAddress[rand.Intn(len(s.TargetAddress))]
			dialer := &net.Dialer{
				LocalAddr: &net.UDPAddr{
					IP: net.ParseIP(*outboundIP),
				},
			}
			remoteConn, err := dialer.Dial("udp", targetAddr)
			if err != nil {
				fmt.Printf("Failed to dial target %s: %v\n", targetAddr, err)
				return
			}
			newSession := &udpSession{conn: remoteConn.(*net.UDPConn)}
			newSession.touch()

			sessionMutex.Lock()
			if existing, ok := sessionMap[key]; ok {
				sessionMutex.Unlock()
				newSession.conn.Close()
				session = existing
			} else {
				sessionMap[key] = newSession
				sessionMutex.Unlock()
				session = newSession

				fmt.Printf("UDP %s<>%s<>%s\n", remoteAddr, remoteConn.LocalAddr(), targetAddr)

				// Read response from target and forward back to client until idle timeout or error.
				go func(sess *udpSession, clientAddr *net.UDPAddr, key string) {
					defer removeSession(key, sess)
					respBuffer := make([]byte, 65535)
					for {
						_ = sess.conn.SetReadDeadline(time.Now().Add(udpIdleTimeout))
						rn, err := sess.conn.Read(respBuffer)
						if err != nil {
							var ne net.Error
							if errors.As(err, &ne) && ne.Timeout() {
								if time.Since(time.Unix(0, sess.lastActive.Load())) < udpIdleTimeout {
									continue
								}
								return
							}
							if !errors.Is(err, net.ErrClosed) {
								fmt.Printf("Error reading from target: %v\n", err)
							}
							return
						}
						sess.touch()
						if _, err = conn.WriteToUDP(respBuffer[:rn], clientAddr); err != nil {
							if !errors.Is(err, net.ErrClosed) {
								fmt.Printf("Error writing back to client: %v\n", err)
							}
							return
						}
					}
				}(session, remoteAddr, key)
			}

			session.touch()
			if _, err := session.conn.Write(data); err != nil {
				fmt.Printf("Error sending to target: %v\n", err)
				removeSession(key, session)
			}
		}(data, remoteAddr, key)
	}
}

func tuneTCPConn(c net.Conn) {
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return
	}
	_ = tc.SetNoDelay(true)
	_ = tc.SetKeepAlive(true)
	_ = tc.SetKeepAlivePeriod(tcpKeepAlivePeriod)
}

func closeWrite(c net.Conn) bool {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return true
	}
	return false
}

// relayTCP copies traffic bidirectionally between a and b.
// Passing raw *net.TCPConn on both sides allows Go's io.Copy on Linux to use
// kernel-to-kernel splice(2) zero-copy instead of user-space read/write loops.
func relayTCP(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(a, b)
		if closeWrite(a) {
			_ = a.SetReadDeadline(time.Now().Add(tcpHalfCloseTimeout))
		} else {
			_ = a.Close()
		}
	}()
	_, _ = io.Copy(b, a)
	if closeWrite(b) {
		_ = b.SetReadDeadline(time.Now().Add(tcpHalfCloseTimeout))
	} else {
		_ = b.Close()
	}
	wg.Wait()
}

func (s *service) handleTCP(conn net.Conn) {
	defer conn.Close()
	tuneTCPConn(conn)

	clientAddr := conn.RemoteAddr()
	localAddr := conn.LocalAddr()
	rawConn := conn
	if *proxyIn {
		pc, err := readProxyV2(rawConn)
		if err != nil {
			fmt.Printf("TCP %s rejected: %v\n", rawConn.RemoteAddr(), err)
			return
		}
		clientAddr = pc.RemoteAddr()
		localAddr = pc.LocalAddr()
		rawConn = unwrapConn(pc)
	}

	dialer := &net.Dialer{
		Timeout:   tcpDialTimeout,
		KeepAlive: tcpKeepAlivePeriod,
		LocalAddr: &net.TCPAddr{
			IP: net.ParseIP(*outboundIP),
		},
	}
	if runtime.GOOS == "linux" {
		dialer.SetMultipathTCP(*multipathTCP)
	}
	remote, err := dialer.Dial("tcp", s.TargetAddress[rand.Intn(len(s.TargetAddress))])
	if err != nil {
		fmt.Println(err)
		return
	}
	defer remote.Close()
	tuneTCPConn(remote)

	if *proxyOut {
		if _, err := remote.Write(buildProxyV2(clientAddr, localAddr)); err != nil {
			fmt.Printf("Failed to send PROXY v2 header to %s: %v\n", remote.RemoteAddr(), err)
			return
		}
	}

	fmt.Printf("TCP %s<>%s<>%s\n", clientAddr, localAddr, remote.RemoteAddr())
	if *multipathTCP {
		fmt.Println((remote.(*net.TCPConn)).MultipathTCP())
	}
	relayTCP(rawConn, remote)
}
