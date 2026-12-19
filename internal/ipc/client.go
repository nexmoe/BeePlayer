package ipc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// ErrUnavailable means no running app accepted a connection. Requests that
// may already have reached the app never return this error.
var ErrUnavailable = errors.New("BeePlayer IPC is unavailable")

type Client struct {
	// Endpoint defaults to DefaultEndpoint when empty.
	Endpoint string
}

// Open sends one request. With KeepRunning it waits for the playback session
// to close. Canceling ctx disconnects the CLI without shutting down the app.
// A stdin reader may be read asynchronously and should allow its owner to
// interrupt a blocked read if the request terminates early.
func (c Client) Open(ctx context.Context, request OpenRequest, stdin io.Reader) (OpenResponse, error) {
	if request.Stdin && stdin == nil {
		return OpenResponse{}, errors.New("IPC stdin requested without an input reader")
	}
	endpoint := c.Endpoint
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return OpenResponse{}, err
		}
	}
	conn, token, err := dial(ctx, endpoint)
	if err != nil {
		if ctx.Err() != nil {
			return OpenResponse{}, ctx.Err()
		}
		return OpenResponse{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	conn.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	if err := writeMessage(conn, envelope{Token: token, Request: request}); err != nil {
		return OpenResponse{}, contextError(ctx, err)
	}
	conn.SetWriteDeadline(time.Time{})
	var stdinResult <-chan error
	if request.Stdin {
		ch := make(chan error, 1)
		stdinResult = ch
		go func() {
			readErr, writeErr := sendInput(conn, stdin)
			ch <- errors.Join(readErr, writeErr)
			// The server can finish while input is still coming in. Preserve
			// its response when a write fails because it closed the stream.
			if readErr != nil {
				conn.Close()
			}
		}()
	} else {
		conn.SetReadDeadline(time.Now().Add(handshakeTimeout))
	}

	var response OpenResponse
	for {
		var next OpenResponse
		if err := readMessage(conn, &next); err != nil {
			select {
			case inputErr := <-stdinResult:
				if inputErr != nil {
					err = inputErr
				}
			default:
			}
			return response, contextError(ctx, err)
		}
		if !next.OK {
			return next, fmt.Errorf("BeePlayer: %s", next.Error)
		}
		if response.OK {
			if next.SessionID != response.SessionID {
				return response, errors.New("BeePlayer IPC returned a different session ID")
			}
			return next, nil
		}
		response = next
		if !request.KeepRunning {
			return response, nil
		}
		conn.SetReadDeadline(time.Time{})
	}
}

func sendInput(w io.Writer, stdin io.Reader) (readErr, writeErr error) {
	buffer := make([]byte, maxChunk)
	for {
		n, err := stdin.Read(buffer)
		if n > 0 {
			if writeErr := writeFrame(w, buffer[:n], maxChunk); writeErr != nil {
				return nil, writeErr
			}
		}
		if errors.Is(err, io.EOF) {
			return nil, writeFrame(w, nil, maxChunk)
		}
		if err != nil {
			return err, nil
		}
	}
}

func contextError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func endpointError(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return err
}
