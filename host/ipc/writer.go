package ipc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// ErrWriterClosed is returned when attempting to Send on a closed Writer.
var ErrWriterClosed = errors.New("ipc writer is closed")

// Writer provides a thread-safe, buffered stdout writer for JSON Lines IPC messages.
// It uses a FIFO channel of capacity DefaultQueueSize (256) and a dedicated writer goroutine
// to prevent blocking the host UI event loop while providing backpressure.
type Writer struct {
	out       io.Writer
	ch        chan []byte
	done      chan struct{}
	sendWg    sync.WaitGroup
	workerWg  sync.WaitGroup
	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
}

// NewWriter creates a new Writer writing to out. If out is nil, os.Stdout is used.
func NewWriter(out io.Writer) *Writer {
	if out == nil {
		out = os.Stdout
	}
	w := &Writer{
		out:  out,
		ch:   make(chan []byte, DefaultQueueSize),
		done: make(chan struct{}),
	}
	w.workerWg.Add(1)
	go w.run()
	return w
}

func (w *Writer) run() {
	defer w.workerWg.Done()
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
// 3. Closes the message channel and waits for the background worker to flush remaining queued messages.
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

		// Wait for background worker to flush all queued items.
		w.workerWg.Wait()
	})
	return nil
}
