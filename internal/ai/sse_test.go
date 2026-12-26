package ai_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/providerutils"
)

func TestSSE(t *testing.T) {
	t.Run("user stops a live response without waiting for the next event", func(t *testing.T) {
		// Given a provider that flushes one multiline event and stays connected.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "id: 1\r\nevent: transcript\r\ndata: line one\r\ndata: line two\r\n\r\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		defer server.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		resp, _, err := providerutils.PostJSON(ctx, providerutils.PostJSONOptions{URL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		// When the caller cancels after the first complete event.
		var received bool
		for event, err := range ai.SSE(resp.Body) {
			if err != nil {
				// Then the read reports cancellation, without waiting for the deadline.
				if !received || !errors.Is(err, context.Canceled) {
					t.Fatalf("stream ended with %v", err)
				}
				return
			}
			if event.ID != "1" || event.Event != "transcript" || event.Data != "line one\nline two" {
				t.Fatalf("event = %+v", event)
			}
			received = true
			cancel()
		}
		t.Fatal("missing cancellation error")
	})

	t.Run("user keeps the last complete delta and gets an error for a truncated stream", func(t *testing.T) {
		// Given an HTTP body cut off partway through the second event.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "512")
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"type\":\"text-delta\",\"id\":\"t\",\"delta\":\"hello\"}\n\ndata: {\"type\":")
		}))
		defer server.Close()
		resp, _, err := providerutils.PostJSON(t.Context(), providerutils.PostJSONOptions{URL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		// When the client consumes the UI stream.
		var text string
		for chunk, err := range ai.ParseUIMessageStream(resp.Body) {
			if err != nil {
				// Then the incomplete event is discarded and the transport error is visible.
				if text != "hello" || !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("received %q, error %v", text, err)
				}
				return
			}
			text += chunk.Delta
		}
		t.Fatal("truncated stream was accepted")
	})
}
