package diagnostics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"
)

type shortReadTransport struct{ body io.ReadCloser }

func (s shortReadTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: s.body, Header: make(http.Header)}, nil
}

type shortDownloadBody struct {
	remaining int
	final     error
	closed    bool
	cancel    context.CancelFunc
}

func (b *shortDownloadBody) Read(p []byte) (int, error) {
	n := min(len(p), 17, b.remaining)
	b.remaining -= n
	if b.remaining == 0 {
		if b.cancel != nil {
			b.cancel()
		}
		return n, b.final
	}
	return n, nil
}
func (b *shortDownloadBody) Close() error { b.closed = true; return nil }

func TestDownloadChargesOnlyReadBytes(t *testing.T) {
	for _, size := range []int{0, 37, chunk + 37} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			body := &shortDownloadBody{remaining: size, final: io.EOF}
			b := &bucket{tokens: 2 * chunk, burst: 2 * chunk, last: time.Now()}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			n, stop, err := (&Runner{}).download(ctx, &http.Client{Transport: shortReadTransport{body}}, "http://example.test/file", 0, 2*chunk, false, b)
			if n != int64(size) || stop != "complete" || err != nil {
				t.Fatalf("n=%d stop=%s err=%v", n, stop, err)
			}
			if b.tokens != float64(2*chunk-size) {
				t.Fatalf("remaining tokens=%v, want %d", b.tokens, 2*chunk-size)
			}
			if !body.closed {
				t.Fatal("body not closed")
			}
		})
	}
}

func TestDownloadRefundsPartialError(t *testing.T) {
	failure := errors.New("body failed")
	for _, terminal := range []error{failure, context.DeadlineExceeded} {
		body := &shortDownloadBody{remaining: 5, final: terminal}
		b := &bucket{tokens: chunk, burst: chunk, last: time.Now()}
		n, stop, err := (&Runner{}).download(context.Background(), &http.Client{Transport: shortReadTransport{body}}, "http://example.test/file", 0, chunk, false, b)
		if n != 5 || stop != "error" || !errors.Is(err, terminal) {
			t.Fatalf("n=%d stop=%s err=%v", n, stop, err)
		}
		if b.tokens != chunk-5 {
			t.Fatalf("unread bytes charged: %v", b.tokens)
		}
	}
}

func TestDownloadSharedBucketStaysBounded(t *testing.T) {
	const streams = 4
	const limit = 5000
	b := &bucket{tokens: 2 * chunk, burst: 2 * chunk, last: time.Now()}
	var wg sync.WaitGroup
	for range streams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			body := &shortDownloadBody{remaining: 2 * limit, final: io.EOF}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			n, stop, err := (&Runner{}).download(ctx, &http.Client{Transport: shortReadTransport{body}}, "http://example.test/file", 0, limit, false, b)
			if n != limit || stop != "byte_limit" || err != nil || body.remaining != limit {
				t.Errorf("n=%d stop=%s err=%v unread=%d", n, stop, err, body.remaining)
			}
		}()
	}
	wg.Wait()
	if b.tokens != 2*chunk-streams*limit {
		t.Fatalf("shared tokens=%v", b.tokens)
	}
}

func TestDownloadRefundsPartialCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body := &shortDownloadBody{remaining: 5, final: context.Canceled, cancel: cancel}
	b := &bucket{tokens: chunk, burst: chunk, last: time.Now()}
	n, stop, err := (&Runner{}).download(ctx, &http.Client{Transport: shortReadTransport{body}}, "http://example.test/file", 0, chunk, false, b)
	if n != 5 || stop != "time_limit" || err != nil || b.tokens != chunk-5 {
		t.Fatalf("n=%d stop=%s err=%v tokens=%v", n, stop, err, b.tokens)
	}
}
