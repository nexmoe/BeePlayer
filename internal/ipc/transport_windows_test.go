//go:build windows

package ipc

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestWindowsAuthentication(t *testing.T) {
	t.Run("user needs the current token to open media over loopback", func(t *testing.T) {
		// Given a published port and secret in an isolated account directory.
		endpoint := testEndpoint(t)
		srv, err := Listen(endpoint, func(_ context.Context, _ OpenRequest, _ io.Reader) (Session, error) {
			return Session{ID: "authorized"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		conn, _, err := dial(t.Context(), endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(time.Second))
		// When a local client supplies the wrong token.
		if err := writeMessage(conn, envelope{Token: "invalid"}); err != nil {
			t.Fatal(err)
		}
		var denied OpenResponse
		if err := readMessage(conn, &denied); err != nil {
			t.Fatal(err)
		}
		// Then the server denies it and the registered client can still open media.
		if denied.OK || denied.Error != "invalid IPC token" || denied.SessionID != "" {
			t.Fatalf("response = %+v", denied)
		}
		if accepted, err := (Client{Endpoint: endpoint}).Open(t.Context(), OpenRequest{}, nil); err != nil || accepted.SessionID != "authorized" {
			t.Fatalf("response = %+v, %v", accepted, err)
		}
	})
}
