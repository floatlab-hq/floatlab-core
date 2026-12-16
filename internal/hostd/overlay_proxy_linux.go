package hostd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/docker"
	"github.com/vishvananda/netns"
)

type listenerKey struct {
	protocol string
	address  netip.AddrPort
}
type binding struct {
	stack   string
	port    compose.PrivatePort
	targets []backendTarget
}

type backendTarget struct {
	netip.AddrPort
	sandbox, namespace string
}

// Open the socket in the inspected container's namespace. A stale mapping
// cannot follow a recycled Docker IPv4 address to a different stack.
func (b backendTarget) dial(ctx context.Context, protocol string) (net.Conn, error) {
	ns, err := netns.GetFromPath(b.sandbox)
	if err != nil {
		return nil, err
	}
	defer ns.Close()
	if ns.UniqueId() != b.namespace {
		return nil, errors.New("container network changed")
	}
	var conn net.Conn
	err = inNamespace(ns, func() error {
		var e error
		conn, e = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, protocol, b.String())
		return e
	})
	if err != nil && conn != nil {
		conn.Close()
		conn = nil
	}
	return conn, err
}

func resolveBindings(a overlay.Stack, containers []docker.OverlayContainer, bindings map[listenerKey]binding, status *overlay.StackStatus) error {
	for _, port := range a.Ports {
		if port.Protocol == "sctp" {
			status.Error = "SCTP is only available through IPv4 publication"
			continue
		}
		matched := false
		for _, c := range containers {
			if !c.Healthy || c.Service != port.Service {
				continue
			}
			ports := []uint16{port.Port}
			if port.Port == 0 {
				ports = c.Bindings[fmt.Sprintf("%d/%s", port.Target, port.Protocol)]
			}
			for _, n := range ports {
				if port.Port == 0 && port.Published != "" && port.Published != "0" {
					lo, hi, err := nat.ParsePortRange(port.Published)
					if err != nil || uint64(n) < lo || uint64(n) > hi {
						continue
					}
				}
				if !c.Backend.IsValid() || n == 0 {
					continue
				}
				key := listenerKey{port.Protocol, netip.AddrPortFrom(a.Address(), n)}
				b, ok := bindings[key]
				if ok && (b.port.Service != port.Service || b.port.Target != port.Target) {
					return fmt.Errorf("conflicting private port %d/%s", n, port.Protocol)
				}
				if !ok {
					b = binding{stack: a.ID, port: port}
					b.port.Port = n
					status.Ports = append(status.Ports, b.port)
				}
				target := backendTarget{netip.AddrPortFrom(c.Backend, port.Target), c.Sandbox, c.Namespace}
				if !slices.Contains(b.targets, target) {
					b.targets = append(b.targets, target)
				}
				bindings[key] = b
				matched = true
			}
		}
		if !matched {
			return fmt.Errorf("waiting for healthy %s backend on %d/%s", port.Service, port.Target, port.Protocol)
		}
	}
	return nil
}

type forwarder struct {
	binding
	socket io.Closer
	cancel context.CancelFunc
	next   atomic.Uint64
}

func (m *overlayManager) closeStack(id string) {
	for key, f := range m.listeners {
		if id == "" || id == f.stack {
			f.cancel()
			f.socket.Close()
			delete(m.listeners, key)
		}
	}
}

func (m *overlayManager) reconcileListeners(wanted map[listenerKey]binding) error {
	for key, f := range m.listeners {
		b, ok := wanted[key]
		if !ok || !slices.Equal(f.targets, b.targets) || f.stack != b.stack {
			f.cancel()
			f.socket.Close()
			delete(m.listeners, key)
		}
	}
	for key, b := range wanted {
		if m.listeners[key] != nil {
			continue
		}
		f := &forwarder{binding: b}
		// Bind only inside the private service namespace.
		err := inNamespace(m.serviceNS, func() error {
			var err error
			switch key.protocol {
			case "tcp":
				f.socket, err = net.ListenTCP("tcp6", net.TCPAddrFromAddrPort(key.address))
			case "udp":
				f.socket, err = net.ListenUDP("udp6", net.UDPAddrFromAddrPort(key.address))
			default:
				return errors.New("unsupported protocol")
			}
			return err
		})
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		f.cancel = cancel
		m.listeners[key] = f
		switch sock := f.socket.(type) {
		case *net.TCPListener:
			go f.tcp(ctx, sock)
		case *net.UDPConn:
			go f.udp(ctx, sock)
		}
	}
	return nil
}

func (f *forwarder) target() backendTarget {
	return f.targets[(f.next.Add(1)-1)%uint64(len(f.targets))]
}

func (f *forwarder) tcp(ctx context.Context, l *net.TCPListener) {
	slots := make(chan struct{}, 512)
	for {
		client, err := l.AcceptTCP()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			client.Close()
			continue
		}
		go func() {
			defer func() { client.Close(); <-slots }()
			conn, err := f.target().dial(ctx, "tcp")
			if err != nil {
				return
			}
			backend := conn.(*net.TCPConn)
			defer backend.Close()
			stop := context.AfterFunc(ctx, func() { backend.Close(); client.Close() })
			defer stop()
			done := make(chan struct{})
			go func() { io.Copy(backend, client); backend.CloseWrite(); close(done) }()
			io.Copy(client, backend)
			client.CloseWrite()
			<-done
		}()
	}
}

func (f *forwarder) udp(ctx context.Context, l *net.UDPConn) {
	var mu sync.Mutex
	sessions := map[netip.AddrPort]*net.UDPConn{}
	buf := make([]byte, 65535)
	for {
		n, src, err := l.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		mu.Lock()
		backend := sessions[src]
		if backend == nil && len(sessions) < 512 {
			conn, dialErr := f.target().dial(ctx, "udp")
			if dialErr == nil {
				backend = conn.(*net.UDPConn)
				sessions[src] = backend
				backend.SetReadDeadline(time.Now().Add(time.Minute))
				go func() {
					stop := context.AfterFunc(ctx, func() { backend.Close() })
					defer stop()
					defer func() { backend.Close(); mu.Lock(); delete(sessions, src); mu.Unlock() }()
					response := make([]byte, 65535)
					for {
						n, err := backend.Read(response)
						if err != nil {
							return
						}
						if _, err = l.WriteToUDPAddrPort(response[:n], src); err != nil {
							return
						}
					}
				}()
			}
		}
		mu.Unlock()
		if backend != nil {
			backend.SetReadDeadline(time.Now().Add(time.Minute))
			backend.Write(buf[:n])
		}
	}
}
