package bastion

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// deliveringTunnel is a tunnel that can accept a stream's close frame without a
// socket behind it — deliver() calls Stream.Close(), and Close() always tells
// the agent, so the tunnel under test needs somewhere for that frame to land.
func deliveringTunnel() *Tunnel {
	return &Tunnel{
		ClusterID: 1,
		out:       make(chan []byte, 8),
		bulk:      make(chan []byte, 8),
		queueWait: 20 * time.Millisecond,
		pending:   map[string]*pendingCall{},
		streams:   map[string]*Stream{},
		closed:    make(chan struct{}),
	}
}

// The load-bearing case this fix exists for: a bulk transfer that arrives
// faster than a byte-count ceiling of 256 chunks would allow must not be
// killed as long as the running total a consumer has not yet caught up on
// stays under the byte bound. Regression test for the `kubectl cp` failure
// found in manual e2e verification — a 150MB download died at ~16MB under the
// old 256-chunk-only bound with no consumer stall at all.
//
// Delivery and consumption happen in lockstep here, on one goroutine, rather
// than racing a background reader against the pushes below: deliver() runs on
// the tunnel's single read loop in production too, so nothing about this test
// needs two goroutines, and a background reader only made the test flaky —
// whether it got scheduled in time before the loop finished pushing was down
// to the Go runtime, not to the bound being exercised.
func TestABurstUnderTheByteBoundSurvivesWithAConsumerDraining(t *testing.T) {
	tunnel := deliveringTunnel()
	stream := newStream("s1", tunnel)
	tunnel.streams["s1"] = stream

	chunk := make([]byte, 32<<10) // the agent's own chunk size
	const chunks = 1500           // ~48MB total, well past the old 256*32KB ceiling
	const batch = 400             // ~12.5MB per batch, comfortably under the byte bound

	for i := 0; i < chunks; i++ {
		stream.deliver(StreamData{Data: chunk})
		select {
		case <-stream.closed:
			t.Fatalf("closed after %d/%d chunks, before the byte bound should have been reached: %v", i+1, chunks, stream.Err())
		default:
		}

		if (i+1)%batch == 0 {
			for j := 0; j < batch; j++ {
				got := <-stream.Chunks()
				stream.Consumed(len(got.Data))
			}
		}
	}
}

// A consumer that never reads at all is what the byte bound exists to catch —
// it must still lose its stream, just at the byte ceiling rather than the old
// 256-chunk one.
func TestAStalledConsumerStillLosesItsStreamAtTheByteBound(t *testing.T) {
	tunnel := deliveringTunnel()
	stream := newStream("s1", tunnel)
	tunnel.streams["s1"] = stream

	chunk := make([]byte, 32<<10)
	closed := false
	for i := 0; i < streamBufferBytes/len(chunk)+2; i++ {
		stream.deliver(StreamData{Data: chunk})
		select {
		case <-stream.closed:
			closed = true
		default:
		}
		if closed {
			break
		}
	}

	if !closed {
		t.Fatal("a stream with nobody draining it must close once it exceeds the byte bound")
	}
	if !errors.Is(stream.Err(), ErrStreamBacklog) {
		t.Fatalf("expected ErrStreamBacklog, got %v", stream.Err())
	}
}

// deliver() must never block, no matter which bound a stalled consumer trips —
// blocking here would stall the tunnel's one read loop, shared by every stream
// on the cluster. This is the same property registry_queue_test.go pins for
// the write side.
func TestDeliverNeverBlocksOnAStalledConsumer(t *testing.T) {
	tunnel := deliveringTunnel()
	stream := newStream("s1", tunnel)
	tunnel.streams["s1"] = stream

	chunk := make([]byte, 32<<10)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < streamBufferBytes/len(chunk)+10; i++ {
			stream.deliver(StreamData{Data: chunk})
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deliver() blocked on a stalled consumer")
	}
}

// A consumer closing its stream while the read loop delivers to it must never
// panic the read loop: the send and the close are ordered, so a chunk either
// lands before the close or is dropped after it. Before, a chunk checked
// against an open stream and sent after Close had closed the channel panicked
// the tunnel's only reader.
func TestDeliverRacingCloseNeverPanics(t *testing.T) {
	for range 2000 {
		tunnel := deliveringTunnel()
		tunnel.out = make(chan []byte, 4096)
		stream := newStream("s1", tunnel)
		tunnel.streams["s1"] = stream

		start := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-start
			for range 64 {
				stream.deliver(StreamData{Data: []byte("x")})
			}
		}()
		close(start)
		stream.Close(nil)
		<-done

		for chunk := range stream.Chunks() {
			stream.Consumed(len(chunk.Data))
		}
		if queued := stream.queued.Load(); queued != 0 {
			t.Fatalf("after the close, %d bytes are still counted as queued", queued)
		}
	}
}

// Both ways the read loop ends a stream, with a queue nobody is draining. While
// it waits, no answer, output or pong is read for anybody on the cluster.
func TestTheReadLoopEndsAStreamWithoutWaitingForTheQueue(t *testing.T) {
	tunnel := deliveringTunnel()
	tunnel.queueWait = 5 * time.Second
	for len(tunnel.out) < cap(tunnel.out) {
		tunnel.out <- nil
	}

	started := time.Now()
	backlogged := newStream("s1", tunnel)
	backlogged.deliver(StreamData{Data: make([]byte, streamBufferBytes)})
	backlogged.deliver(StreamData{Data: []byte("one more")})
	if took := time.Since(started); took > time.Second {
		t.Fatalf("dropping a backlogged stream held the read loop for %s", took)
	}
	if !errors.Is(backlogged.Err(), ErrStreamBacklog) {
		t.Fatalf("the stream ended with %v", backlogged.Err())
	}

	// Once there is room the agent is told, so it stops sending.
	for {
		select {
		case frame := <-tunnel.out:
			if frame == nil {
				continue
			}
			if !strings.Contains(string(frame), string(MessageStreamClose)) {
				t.Fatalf("queued %s", frame)
			}
			return
		case <-time.After(3 * time.Second):
			t.Fatal("the agent was never told")
		}
	}
}
