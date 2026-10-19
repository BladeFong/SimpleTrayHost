package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

var (
	// ErrWriterClosed is returned when attempting to Send on a closed Writer.
	ErrWriterClosed = errors.New("ipc writer is closed")

	// ErrWriterDrainTimeout is returned when Close times out waiting for queued messages to drain.
	ErrWriterDrainTimeout = errors.New("timeout waiting for ipc writer to drain")
)

// Writer provides a thread-safe, buffered stdout writer for JSON Lines IPC messages.
// It uses a FIFO channel of capacity DefaultQueueSize (256) and a dedicated writer goroutine
// to prevent blocking the host UI event loop while providing backpressure.
type Writer struct {
	out        io.Writer
	ch         chan []byte
	done       chan struct{}
	sendWg     sync.WaitGroup
	workerDone chan struct{}
	mu         sync.Mutex
	closed     bool
	closeOnce  sync.Once
	closeErr   error
}

// NewWriter creates a new Writer writing to out. If out is nil, os.Stdout is used.
func NewWriter(out io.Writer) *Writer {
	if out == nil {
		out = os.Stdout
	}
	w := &Writer{
		out:        out,
		ch:         make(chan []byte, DefaultQueueSize),
		done:       make(chan struct{}),
		workerDone: make(chan struct{}),
	}
	go w.run()
	return w
}

func (w *Writer) run() {
	defer close(w.workerDone)
	bw := bufio.NewWriter(w.out)
	for data := range w.ch {
		if _, err := bw.Write(data); err != nil {
			// Write error (e.g. pipe closed); continue draining channel to avoid deadlocks.
			continue
		}
		_ = bw.Flush()
	}
	_ = bw.Flush()
}

// Send serializes msg to compact single-line JSON with trailing '\n' and queues it.
// If the buffer queue is full, Send blocks until space becomes available.
// If the writer is closed or closing, ErrWriterClosed is returned.
func (w *Writer) Send(msg any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("failed to marshal IPC message: %w", err)
	}
	data = append(data, '\n')

	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return ErrWriterClosed
	}
	w.sendWg.Add(1)
	w.mu.Unlock()
	defer w.sendWg.Done()

	select {
	case w.ch <- data:
		return nil
	case <-w.done:
		return ErrWriterClosed
	}
}

// Close gracefully closes the writer:
// 1. Marks the writer closed so no new Send calls are accepted.
// 2. Signals any blocked Send calls to abort and return ErrWriterClosed.
// 3. Closes the message channel.
// 4. Waits for the background worker to flush remaining queued messages, up to 1 second timeout.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() {
		w.mu.Lock()
		w.closed = true
		close(w.done)
		w.mu.Unlock()

		// Wait for all in-flight Send operations to exit.
		w.sendWg.Wait()

		// Safely close message channel; no more sends can occur.
		close(w.ch)

		// Wait for background worker to flush with a 1-second timeout.
		select {
		case <-w.workerDone:
			w.closeErr = nil
		case <-time.After(1 * time.Second):
			w.closeErr = ErrWriterDrainTimeout
		}
	})
	return w.closeErr
}
