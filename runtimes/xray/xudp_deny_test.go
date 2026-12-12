package managedxray

import (
	"context"
	"testing"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/transport"
	"github.com/xtls/xray-core/transport/pipe"
	"golang.org/x/time/rate"
)

func TestManagedDispatcherRejectsTimeoutOnlyXUDP(t *testing.T) {
	r := &Runtime{}
	d := &managedDispatcher{runtime: r}
	ctx := session.ContextWithTimeoutOnly(context.Background(), true)
	dst := xnet.UDPDestination(xnet.ParseAddress("9.9.9.9"), 53)

	link, err := d.Dispatch(ctx, dst)
	if err == nil || link != nil {
		t.Fatalf("TimeoutOnly XUDP Dispatch succeeded: link=%v err=%v", link, err)
	}
	if r.rejected.Load() != 1 {
		t.Fatalf("rejected count=%d want 1", r.rejected.Load())
	}

	rIn, wIn := pipe.New()
	defer rIn.Interrupt()
	defer wIn.Interrupt()
	if err := d.DispatchLink(ctx, dst, &transport.Link{Reader: rIn, Writer: wIn}); err == nil {
		t.Fatal("TimeoutOnly XUDP DispatchLink accepted")
	}
	if r.rejected.Load() != 2 {
		t.Fatalf("rejected count=%d want 2", r.rejected.Load())
	}
}

func TestWaitRateHandlesDatagramsLargerThanChunkSize(t *testing.T) {
	limiter := rate.NewLimiter(rate.Limit(1024*1024), chunkSize)
	if err := waitRate(context.Background(), limiter, chunkSize+2048); err != nil {
		t.Fatalf("waitRate failed on datagram > chunkSize: %v", err)
	}
}
