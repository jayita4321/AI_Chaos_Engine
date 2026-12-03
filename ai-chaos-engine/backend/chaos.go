package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"math/rand"
	"time"
)

// chaosCfg is the per-response snapshot of the rules that apply to it.
type chaosCfg struct {
	sabotage    bool
	mode        string
	warp        bool
	delay       time.Duration
	afterTokens int
	repeat      bool
	onStall     func() // called each time a stall actually happens
}

// newChaosBody wraps an upstream body in a streaming transformer. Data moves
// through an io.Pipe in small chunks, so memory use stays flat no matter how
// long the model keeps talking, and every write is flushed to the client by
// the reverse proxy (FlushInterval = -1).
func newChaosBody(ctx context.Context, src io.ReadCloser, sse bool, c chaosCfg) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		defer src.Close()
		var err error
		if sse {
			err = pumpSSE(ctx, src, pw, c)
		} else {
			err = pumpRaw(ctx, src, pw, c)
		}
		pw.CloseWithError(err) // nil error means a clean EOF
	}()
	return pr
}

// pumpSSE reads one Server-Sent-Events line at a time, so a "token" is a
// real "data:" event, then stalls and/or corrupts it before forwarding.
func pumpSSE(ctx context.Context, src io.Reader, dst io.Writer, c chaosCfg) error {
	br := bufio.NewReaderSize(src, 4096)
	tokens := 0
	stalled := false
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if isTokenLine(line) {
				tokens++
				if c.warp && tokens > c.afterTokens && (c.repeat || !stalled) {
					stalled = true
					if c.onStall != nil {
						c.onStall()
					}
					if !sleepCtx(ctx, c.delay) {
						return ctx.Err()
					}
				}
				if c.sabotage {
					line = sabotage(line, c.mode)
				}
			}
			if _, werr := dst.Write(line); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// pumpRaw handles non-streaming responses (plain JSON) chunk by chunk.
func pumpRaw(ctx context.Context, src io.Reader, dst io.Writer, c chaosCfg) error {
	buf := make([]byte, 4096)
	chunks := 0
	stalled := false
	for {
		n, err := src.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			chunks++
			if c.warp && chunks > c.afterTokens && (c.repeat || !stalled) {
				stalled = true
				if c.onStall != nil {
					c.onStall()
				}
				if !sleepCtx(ctx, c.delay) {
					return ctx.Err()
				}
			}
			if c.sabotage {
				chunk = sabotage(chunk, c.mode)
			}
			if _, werr := dst.Write(chunk); werr != nil {
				return werr
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func isTokenLine(line []byte) bool {
	return bytes.HasPrefix(line, []byte("data:")) && !bytes.Contains(line, []byte("[DONE]"))
}

func sabotage(b []byte, mode string) []byte {
	switch mode {
	case "garbage":
		return insertGarbage(b)
	case "both":
		return insertGarbage(stripClosingBrace(b))
	default:
		return stripClosingBrace(b)
	}
}

// stripClosingBrace deletes the last '}' so the JSON can no longer parse.
func stripClosingBrace(b []byte) []byte {
	i := bytes.LastIndexByte(b, '}')
	if i < 0 {
		return b
	}
	out := make([]byte, 0, len(b)-1)
	out = append(out, b[:i]...)
	return append(out, b[i+1:]...)
}

var garbage = []string{"@#$%^&", "\x00\x00", "<<???>>", "%%~~!!", "\\u00zz"}

// insertGarbage drops junk into the middle of the line.
func insertGarbage(b []byte) []byte {
	if len(b) < 4 {
		return b
	}
	mid := len(b) / 2
	g := garbage[rand.Intn(len(garbage))]
	out := make([]byte, 0, len(b)+len(g))
	out = append(out, b[:mid]...)
	out = append(out, g...)
	return append(out, b[mid:]...)
}

// sleepCtx waits for d, but returns early (false) if the client goes away.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
