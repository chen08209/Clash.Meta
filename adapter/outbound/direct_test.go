package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/metacubex/mihomo/component/loopback"
	C "github.com/metacubex/mihomo/constant"
)

type testDirectUDPConn struct {
	net.PacketConn
	port   int
	closed bool
}

func (c *testDirectUDPConn) LocalAddr() net.Addr {
	return &net.UDPAddr{Port: c.port}
}

func (c *testDirectUDPConn) Close() error {
	c.closed = true
	return nil
}

func TestDirectUDPRetriesPortCollision(t *testing.T) {
	source := netip.MustParseAddrPort("127.0.0.1:43500")
	destination := netip.MustParseAddrPort("127.0.0.1:443")
	conflicting := &testDirectUDPConn{port: int(source.Port())}
	replacement := &testDirectUDPConn{port: 43501}
	attempts := 0
	conn, err := listenDirectUDP(context.Background(), source, destination, func(_ context.Context, network, address string, target netip.AddrPort) (net.PacketConn, error) {
		if network != "udp" || address != "" || target != destination {
			t.Fatalf("unexpected listen arguments: %q, %q, %s", network, address, target)
		}
		attempts++
		if attempts == 1 {
			return conflicting, nil
		}
		if attempts != 2 || conflicting.closed {
			t.Fatal("first socket must stay open until a replacement is allocated")
		}
		return replacement, nil
	})
	if err != nil || conn != replacement || !conflicting.closed || replacement.closed {
		t.Fatalf("got socket %v and error %v; closed sockets: conflicting=%v replacement=%v", conn, err, conflicting.closed, replacement.closed)
	}
}

func TestDirectUDPAllocationCleanup(t *testing.T) {
	source := netip.MustParseAddrPort("127.0.0.1:43500")
	destination := netip.MustParseAddrPort("127.0.0.1:443")
	listenError := errors.New("listen failed")
	for _, tc := range []struct {
		name        string
		wantErr     error
		wantSockets int
	}{
		{name: "allocation error", wantErr: listenError, wantSockets: 1},
		{name: "cancellation", wantErr: context.Canceled, wantSockets: 1},
		{name: "retry limit", wantErr: loopback.ErrReject, wantSockets: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var sockets []*testDirectUDPConn
			conn, err := listenDirectUDP(ctx, source, destination, func(ctx context.Context, _, _ string, _ netip.AddrPort) (net.PacketConn, error) {
				if ctx.Err() != nil {
					t.Fatal("attempted allocation after cancellation")
				}
				if tc.wantErr == listenError && len(sockets) == 1 {
					return nil, listenError
				}
				socket := &testDirectUDPConn{port: int(source.Port())}
				sockets = append(sockets, socket)
				if tc.wantErr == context.Canceled {
					cancel()
				}
				return socket, nil
			})
			if conn != nil || !errors.Is(err, tc.wantErr) || len(sockets) != tc.wantSockets {
				t.Fatalf("got socket %v, error %v and %d allocations; want no socket, %v and %d allocations", conn, err, len(sockets), tc.wantErr, tc.wantSockets)
			}
			for _, socket := range sockets {
				if !socket.closed {
					t.Fatal("discarded socket is still open")
				}
			}
		})
	}
}

func TestDirectUDPExchangesLoopbackDatagrams(t *testing.T) {
	loopbackIP := netip.MustParseAddr("127.0.0.1")
	server, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(loopbackIP, 0)))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	target := server.LocalAddr().(*net.UDPAddr)
	metadata := &C.Metadata{SrcIP: loopbackIP, DstIP: loopbackIP, DstPort: uint16(target.Port)}
	conn, err := NewDirect().ListenPacketContext(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	if err := server.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.WriteTo([]byte("request"), target); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 32)
	n, peer, err := server.ReadFromUDP(buffer)
	if err != nil || string(buffer[:n]) != "request" {
		t.Fatalf("got request %q, error %v", buffer[:n], err)
	}
	if _, err := server.WriteToUDP([]byte("reply"), peer); err != nil {
		t.Fatal(err)
	}
	n, source, err := conn.ReadFrom(buffer)
	if err != nil || string(buffer[:n]) != "reply" || source.String() != target.String() {
		t.Fatalf("got reply %q from %v, error %v", buffer[:n], source, err)
	}
}
