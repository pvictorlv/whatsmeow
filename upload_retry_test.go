package whatsmeow

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	waLog "go.mau.fi/whatsmeow/util/log"
)

// uploadTestServer answers like the media CDN, but drops the connection mid-request (the client sees
// "unexpected EOF") for the first dropFirst requests. It records the size of every body it fully read.
func uploadTestServer(t *testing.T, dropFirst int32) (*httptest.Server, *atomic.Int32, *[]int) {
	t.Helper()
	var calls atomic.Int32
	var received []int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n <= dropFirst {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack failed: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read body: %v", err)
			return
		}
		received = append(received, len(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"url":"https://cdn/x","direct_path":"/v/x","handle":"h"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls, &received
}

func newUploadTestClient(srv *httptest.Server) *Client {
	return &Client{
		Log:       waLog.Noop,
		mediaHTTP: srv.Client(),
		mediaConnCache: &MediaConn{
			Auth:      "auth",
			TTL:       3600,
			FetchedAt: time.Now(),
			Hosts:     []MediaConnHost{{Hostname: strings.TrimPrefix(srv.URL, "https://")}},
		},
	}
}

func TestUploadRetriesAfterDroppedConnection(t *testing.T) {
	srv, calls, received := uploadTestServer(t, 1)
	cli := newUploadTestClient(srv)

	plaintext := bytes.Repeat([]byte("a"), 64*1024)
	resp, err := cli.Upload(context.Background(), plaintext, MediaImage)
	if err != nil {
		t.Fatalf("upload should succeed on the second attempt: %v", err)
	}
	if resp.DirectPath != "/v/x" {
		t.Fatalf("unexpected direct path %q", resp.DirectPath)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", calls.Load())
	}
	if len(*received) != 1 || uint64((*received)[0]) < resp.FileLength {
		t.Fatalf("retry must send the whole payload again, got %v", *received)
	}
}

func TestUploadReaderRewindsTempFileOnRetry(t *testing.T) {
	srv, calls, received := uploadTestServer(t, 1)
	cli := newUploadTestClient(srv)

	plaintext := bytes.Repeat([]byte("b"), 200*1024)
	resp, err := cli.UploadReader(context.Background(), bytes.NewReader(plaintext), nil, MediaDocument)
	if err != nil {
		t.Fatalf("upload should succeed on the second attempt: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 requests, got %d", calls.Load())
	}
	if len(*received) != 1 || uint64((*received)[0]) < resp.FileLength {
		t.Fatalf("retry must resend the whole temp file, got %v", *received)
	}
}

func TestUploadUsesFallbackClientAfterRepeatedFailures(t *testing.T) {
	srv, calls, _ := uploadTestServer(t, uploadAttemptsPerClient)
	cli := newUploadTestClient(srv)

	var fallbackUsed atomic.Bool
	fallbackTransport := srv.Client().Transport
	cli.SetMediaUploadFallbackHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		fallbackUsed.Store(true)
		return fallbackTransport.RoundTrip(r)
	})})

	if _, err := cli.Upload(context.Background(), []byte("payload"), MediaAudio); err != nil {
		t.Fatalf("upload should succeed through the fallback client: %v", err)
	}
	if !fallbackUsed.Load() {
		t.Fatal("fallback client was not used")
	}
	if calls.Load() != uploadAttemptsPerClient+1 {
		t.Fatalf("expected %d requests, got %d", uploadAttemptsPerClient+1, calls.Load())
	}
}

func TestUploadGivesUpWithoutFallback(t *testing.T) {
	srv, calls, _ := uploadTestServer(t, 100)
	cli := newUploadTestClient(srv)

	if _, err := cli.Upload(context.Background(), []byte("payload"), MediaImage); err == nil {
		t.Fatal("upload should fail when every attempt is dropped")
	}
	if calls.Load() != uploadAttemptsPerClient {
		t.Fatalf("expected %d requests, got %d", uploadAttemptsPerClient, calls.Load())
	}
}

func TestUploadDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	cli := newUploadTestClient(srv)
	cli.SetMediaUploadFallbackHTTPClient(srv.Client())

	if _, err := cli.Upload(context.Background(), []byte("payload"), MediaImage); err == nil {
		t.Fatal("expected an error for a 401")
	}
	if calls.Load() != 1 {
		t.Fatalf("a 4xx must not be retried, got %d requests", calls.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
