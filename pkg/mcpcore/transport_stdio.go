package mcpcore

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"sync"
)

// MaxFrameBytes bounds one JSON-RPC frame on the stdio and HTTP transports.
const MaxFrameBytes = 16 << 20

// DefaultStdioConcurrency bounds concurrently executing stdio requests.
const DefaultStdioConcurrency = 16

// StdioTransport serves newline-delimited JSON-RPC 2.0 over an
// io.Reader/io.Writer pair (os.Stdin/os.Stdout in production, pipes in
// tests). Requests run concurrently, so responses may arrive out of order
// and must be matched by ID; notifications are handled inline, in order.
type StdioTransport struct {
	r   io.Reader
	w   io.Writer
	wMu sync.Mutex

	// MaxConcurrent caps in-flight requests; <= 0 means
	// DefaultStdioConcurrency.
	MaxConcurrent int
}

// NewStdioTransport constructs a stdio transport.
func NewStdioTransport(r io.Reader, w io.Writer) *StdioTransport {
	return &StdioTransport{r: r, w: w}
}

// Serve reads frames until EOF or ctx cancellation, waits for in-flight
// requests, then shuts srv down. It binds srv's notifier to this transport.
func (t *StdioTransport) Serve(ctx context.Context, srv *Server) error {
	srv.SetNotifier(func(n Notification) { _ = t.writeJSON(n) })
	defer srv.Shutdown()

	limit := t.MaxConcurrent
	if limit <= 0 {
		limit = DefaultStdioConcurrency
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	defer wg.Wait()

	var writeErrOnce sync.Once
	var writeErr error
	write := func(v any) {
		if err := t.writeJSON(v); err != nil {
			writeErrOnce.Do(func() { writeErr = err })
		}
	}

	sc := bufio.NewScanner(t.r)
	sc.Buffer(make([]byte, 0, 64*1024), MaxFrameBytes)
	for sc.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		req, errResp := ParseRequest(line)
		if errResp != nil {
			write(errResp)
			continue
		}
		if req.IsNotification() {
			srv.Dispatch(ctx, req)
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer func() {
				<-sem
				wg.Done()
			}()
			if resp := srv.Dispatch(ctx, req); resp != nil {
				write(resp)
			}
		}()
	}
	wg.Wait()
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return writeErr
}

func (t *StdioTransport) writeJSON(v any) error {
	raw, err := marshalFrame(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	t.wMu.Lock()
	defer t.wMu.Unlock()
	_, err = t.w.Write(raw)
	return err
}
