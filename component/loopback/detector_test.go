package loopback

import (
	"errors"
	"net/netip"
	"testing"

	C "github.com/metacubex/mihomo/constant"
)

func TestCheckedLocalPacketSource(t *testing.T) {
	detector := &Detector{}
	localSource := netip.MustParseAddrPort("127.0.0.1:43500")
	remoteSource := netip.MustParseAddrPort("203.0.113.1:43500")
	for _, tc := range []struct {
		name     string
		detector *Detector
		source   netip.AddrPort
		want     netip.AddrPort
	}{
		{name: "local source", detector: detector, source: localSource, want: localSource},
		{name: "nonlocal source", detector: detector, source: remoteSource},
		{name: "disabled detector", source: localSource},
		{name: "unknown source", detector: detector},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := &C.Metadata{SrcIP: tc.source.Addr(), SrcPort: tc.source.Port()}
			got, err := tc.detector.CheckedLocalPacketSource(metadata)
			if err != nil || got != tc.want {
				t.Fatalf("got source %v and error %v, want %v", got, err, tc.want)
			}
		})
	}
	detector.packetConnMap.Store(localSource.Port(), struct{}{})
	metadata := &C.Metadata{SrcIP: localSource.Addr(), SrcPort: localSource.Port()}
	if err := detector.CheckPacketConn(metadata); !errors.Is(err, ErrReject) {
		t.Fatalf("registered local source must still be rejected, got %v", err)
	}
	metadata.SrcIP = remoteSource.Addr()
	if err := detector.CheckPacketConn(metadata); err != nil {
		t.Fatalf("a forwarded source may use a registered port, got %v", err)
	}
}
