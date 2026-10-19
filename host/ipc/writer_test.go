package ipc_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"simple-tray-host/ipc"
)

// syncBuffer is a thread-safe bytes.Buffer wrapper for testing concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *syncBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]byte, s.buf.Len())
	copy(cp, s.buf.Bytes())
	return cp
}

// failingWriter returns an error on Write to simulate a broken pipe or OS write failure.
type failingWriter struct {
	err error
}

func (f *failingWriter) Write(p []byte) (n int, err error) {
	return 0, f.err
}

func TestWriter_SendSingleAndMultiple(t *testing.T) {
	var buf syncBuffer
	w := ipc.NewWriter(&buf)

	msg1 := ipc.NewReadyMsg(1234)
	if err := w.Send(msg1); err != nil {
		t.Fatalf("Send msg1 failed: %v", err)
	}

	msg2 := ipc.NewClickMsg("action-1")
	if err := w.Send(msg2); err != nil {
		t.Fatalf("Send msg2 failed: %v", err)
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	output := buf.String()
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines of output, got %d. Output:\n%s", len(lines), output)
	}

	var parsed1 ipc.ReadyMsg
	if err := json.Unmarshal([]byte(lines[0]), &parsed1); err != nil {
		t.Fatalf("failed to unmarshal line 1: %v", err)
	}
	if parsed1.Type != ipc.TypeReady || parsed1.PID != 1234 {
		t.Errorf("line 1 mismatch: %+v", parsed1)
	}

	var parsed2 ipc.ClickMsg
	if err := json.Unmarshal([]byte(lines[1]), &parsed2); err != nil {
		t.Fatalf("failed to unmarshal line 2: %v", err)
	}
	if parsed2.Type != ipc.TypeClick || parsed2.ID != "action-1" {
		t.Errorf("line 2 mismatch: %+v", parsed2)
	}
}

func TestWriter_CloseAndSendAfterClose(t *testing.T) {
	var buf syncBuffer
	w := ipc.NewWriter(&buf)

	// Send message before close
	if err := w.Send(ipc.NewClickMsg("pre-close")); err != nil {
		t.Fatalf("Send before close failed: %v", err)
	}

	// Close writer
	if err := w.Close(); err != nil {
		t.Fatalf("first Close() failed: %v", err)
	}

	// Double close should be idempotent and return nil
	if err := w.Close(); err != nil {
		t.Fatalf("second Close() failed: %v", err)
	}

	// Send after close must return ErrWriterClosed
	err := w.Send(ipc.NewClickMsg("post-close"))
	if err == nil {
		t.Fatalf("expected error sending after close, got nil")
	}
	if !errors.Is(err, ipc.ErrWriterClosed) {
		t.Errorf("expected ErrWriterClosed, got: %v", err)
	}

	// Verify only pre-close message was written
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	if !strings.Contains(lines[0], `"id":"pre-close"`) {
		t.Errorf("expected pre-close message, got: %s", lines[0])
	}
}

func TestWriter_MarshalError(t *testing.T) {
	var buf syncBuffer
	w := ipc.NewWriter(&buf)
	defer w.Close()

	// Channels cannot be serialized to JSON
	unmarshalable := make(chan int)
	err := w.Send(unmarshalable)
	if err == nil {
		t.Fatalf("expected marshal error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to marshal IPC message") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestWriter_DefaultOutput(t *testing.T) {
	w := ipc.NewWriter(nil)
	if err := w.Close(); err != nil {
		t.Errorf("closing default writer failed: %v", err)
	}
}

func TestWriter_Concurrency(t *testing.T) {
	var buf syncBuffer
	w := ipc.NewWriter(&buf)

	const goroutines = 20
	const messagesPerGoroutine = 50
	const totalMessages = goroutines * messagesPerGoroutine

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for g := 0; g < goroutines; g++ {
		go func(gid int) {
			defer wg.Done()
			for i := 0; i < messagesPerGoroutine; i++ {
				id := fmt.Sprintf("g%d-m%d", gid, i)
				if err := w.Send(ipc.NewClickMsg(id)); err != nil {
					t.Errorf("goroutine %d send %d failed: %v", gid, i, err)
				}
			}
		}(g)
	}

	wg.Wait()

	if err := w.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	output := buf.String()
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	if len(lines) != totalMessages {
		t.Fatalf("expected %d messages, got %d", totalMessages, len(lines))
	}

	receivedIDs := make(map[string]bool, totalMessages)
	for i, line := range lines {
		var msg ipc.ClickMsg
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("line %d is not valid JSON: %v. Line: %q", i, err, line)
		}
		if receivedIDs[msg.ID] {
			t.Errorf("duplicate message received: %s", msg.ID)
		}
		receivedIDs[msg.ID] = true
	}

	if len(receivedIDs) != totalMessages {
		t.Errorf("expected %d distinct IDs, got %d", totalMessages, len(receivedIDs))
	}
}

func TestWriter_ConcurrentSendAndClose(t *testing.T) {
	var buf syncBuffer
	w := ipc.NewWriter(&buf)

	const numSenders = 10
	stopSending := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(numSenders)

	for i := 0; i < numSenders; i++ {
		go func(id int) {
			defer wg.Done()
			idx := 0
			for {
				select {
				case <-stopSending:
					return
				default:
					msg := ipc.NewClickMsg(fmt.Sprintf("sender-%d-%d", id, idx))
					err := w.Send(msg)
					if err != nil {
						if !errors.Is(err, ipc.ErrWriterClosed) {
							t.Errorf("unexpected error from Send: %v", err)
						}
						return
					}
					idx++
					time.Sleep(100 * time.Microsecond)
				}
			}
		}(i)
	}

	// Allow some sends to proceed
	time.Sleep(10 * time.Millisecond)

	// Close concurrently while sends are active
	if err := w.Close(); err != nil {
		t.Errorf("Close failed: %v", err)
	}

	close(stopSending)
	wg.Wait()

	// Every line in buf must be valid JSON
	output := buf.String()
	if len(strings.TrimSpace(output)) > 0 {
		lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
		for idx, line := range lines {
			var m ipc.ClickMsg
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Errorf("corrupted line %d: %q, err: %v", idx, line, err)
			}
		}
	}
}

func TestWriter_UnderlyingWriterError(t *testing.T) {
	fw := &failingWriter{err: errors.New("simulated pipe broken")}
	w := ipc.NewWriter(fw)

	// Sending should not deadlock even if underlying writer fails
	for i := 0; i < 50; i++ {
		_ = w.Send(ipc.NewClickMsg(fmt.Sprintf("item-%d", i)))
	}

	// Close must finish gracefully without hanging
	done := make(chan struct{})
	go func() {
		_ = w.Close()
		close(done)
	}()

	select {
	case <-done:
		// Succeeded gracefully
	case <-time.After(2 * time.Second):
		t.Fatalf("Writer.Close timed out on failing underlying writer")
	}
}

// blockingWriter blocks on Write until unblock channel is closed.
type blockingWriter struct {
	writeStarted chan struct{}
	unblock      chan struct{}
}

func (b *blockingWriter) Write(p []byte) (n int, err error) {
	select {
	case b.writeStarted <- struct{}{}:
	default:
	}
	<-b.unblock
	return len(p), nil
}

func TestWriter_DrainTimeout(t *testing.T) {
	bw := &blockingWriter{
		writeStarted: make(chan struct{}, 1),
		unblock:      make(chan struct{}),
	}
	defer close(bw.unblock)

	w := ipc.NewWriter(bw)

	// Send message to trigger worker Write
	if err := w.Send(ipc.NewClickMsg("slow-msg")); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	// Wait for worker to enter Write
	select {
	case <-bw.writeStarted:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("worker did not enter Write in time")
	}

	// Close should timeout after 1 second
	start := time.Now()
	err := w.Close()
	elapsed := time.Since(start)

	if elapsed < 900*time.Millisecond {
		t.Errorf("expected Close to wait at least ~1s for timeout, elapsed: %v", elapsed)
	}
	if !errors.Is(err, ipc.ErrWriterDrainTimeout) {
		t.Fatalf("expected ErrWriterDrainTimeout, got: %v", err)
	}

	// Idempotent close returns the same cached error
	err2 := w.Close()
	if !errors.Is(err2, ipc.ErrWriterDrainTimeout) {
		t.Errorf("expected second Close to return ErrWriterDrainTimeout, got: %v", err2)
	}
}
