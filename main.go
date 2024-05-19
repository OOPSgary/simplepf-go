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
	"syscall"
)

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
	for i := range l {
		go func() {
			if err := l[i].Serve(); err != nil {
				fmt.Println(err)
			}
		}()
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

func (s *service) handleUDP(conn *net.UDPConn) {
	buffer := make([]byte, 4096)
	sessionMap := make(map[string]*net.UDPConn)
	var sessionMutex sync.Mutex

	for {
		n, remoteAddr, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			fmt.Println(err)
			continue
		}

		// Copy data to avoid race: buffer will be overwritten by next ReadFromUDP
		data := make([]byte, n)
		copy(data, buffer[:n])

		go func(data []byte, remoteAddr *net.UDPAddr) {
			sessionMutex.Lock()
			session, exists := sessionMap[remoteAddr.String()]
			if !exists {
				// Still holding lock to prevent duplicate session creation
				targetAddr := s.TargetAddress[rand.Intn(len(s.TargetAddress))]
				sessionMutex.Unlock()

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
				newSession := remoteConn.(*net.UDPConn)

				sessionMutex.Lock()
				// Double-check: another goroutine may have created it
				if existing, ok := sessionMap[remoteAddr.String()]; ok {
					sessionMutex.Unlock()
					newSession.Close()
					session = existing
				} else {
					sessionMap[remoteAddr.String()] = newSession
					sessionMutex.Unlock()
					session = newSession

					fmt.Printf("UDP %s<>%s<>%s\n", remoteAddr, remoteConn.LocalAddr(), targetAddr)

					// Read response from target and forward back to client
					go func(session *net.UDPConn, remoteAddr *net.UDPAddr) {
						respBuffer := make([]byte, 4096)
						for {
							n, err := session.Read(respBuffer)
							if err != nil {
								if !errors.Is(err, net.ErrClosed) {
									fmt.Printf("Error reading from target: %v\n", err)
								}
								sessionMutex.Lock()
								delete(sessionMap, remoteAddr.String())
								sessionMutex.Unlock()
								session.Close()
								return
							}
							_, err = conn.WriteToUDP(respBuffer[:n], remoteAddr)
							if err != nil {
								fmt.Printf("Error writing back to client: %v\n", err)
								return
							}
						}
					}(session, remoteAddr)
				}
			} else {
				sessionMutex.Unlock()
			}

			// Send data to target
			_, err := session.Write(data)
			if err != nil {
				fmt.Printf("Error sending to target: %v\n", err)
				sessionMutex.Lock()
				delete(sessionMap, remoteAddr.String())
				sessionMutex.Unlock()
				session.Close()
			}
		}(data, remoteAddr)
	}
}

func (s *service) handleTCP(conn net.Conn) {
	defer conn.Close()
	if *proxyIn {
		pc, err := readProxyV2(conn)
		if err != nil {
			fmt.Printf("TCP %s rejected: %v\n", conn.RemoteAddr(), err)
			return
		}
		conn = pc
	}
	dialer := &net.Dialer{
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

	if *proxyOut {
		if _, err := remote.Write(buildProxyV2(conn.RemoteAddr(), conn.LocalAddr())); err != nil {
			fmt.Printf("Failed to send PROXY v2 header to %s: %v\n", remote.RemoteAddr(), err)
			return
		}
	}

	fmt.Printf("TCP %s<>%s<>%s\n", conn.RemoteAddr(), conn.LocalAddr(), remote.RemoteAddr())
	if *multipathTCP {
		fmt.Println((remote.(*net.TCPConn)).MultipathTCP())
	}
	go func(conn, remote net.Conn) {
		io.Copy(conn, remote)
		conn.Close()
		remote.Close()
	}(conn, remote)
	io.Copy(remote, conn)
}
