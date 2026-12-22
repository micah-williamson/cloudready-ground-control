package link

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnotherNetworkIsNoticed(t *testing.T) {
	var has atomic.Value
	has.Store("a")
	l := &Link{times: Times{Look: 5 * time.Millisecond}, addresses: func() string { return has.Load().(string) }}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	_, network := l.watch(ctx)
	quiet := func(what string) {
		select {
		case <-network:
			t.Errorf("noticed %s", what)
		case <-time.After(50 * time.Millisecond):
		}
	}
	quiet("nothing")
	has.Store("")
	quiet("that the network went away")
	has.Store("b")
	select {
	case <-network:
	case <-time.After(5 * time.Second):
		t.Error("didn't notice another network")
	}
}
