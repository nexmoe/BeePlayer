package ipc

import (
	"context"
	"encoding/json"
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

// DevError is a rejected Dev IPC response. Response includes the server's code
// and hint when available.
type DevError struct {
	Response DevResponse
}

func (e *DevError) Error() string {
	if e.Response.Error != "" {
		return "BeePlayer: " + e.Response.Error
	}
	if e.Response.Code != "" {
		return "BeePlayer: " + e.Response.Code
	}
	return "BeePlayer rejected the Dev IPC request"
}

// Open sends one request. With KeepRunning it waits for the playback session
// to close. Canceling ctx disconnects the CLI without shutting down the app.
// A stdin reader may be read asynchronously and should allow its owner to
// interrupt a blocked read if the request terminates early.
func (c Client) Open(ctx context.Context, request OpenRequest, stdin io.Reader) (OpenResponse, error) {
	if request.Stdin && stdin == nil {
		return OpenResponse{}, errors.New("IPC stdin requested without an input reader")
	}
	endpoint, err := c.endpoint()
	if err != nil {
		return OpenResponse{}, err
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
	if err := writeMessage(conn, envelope{Token: token, Request: &request}); err != nil {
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

func (c Client) endpoint() (string, error) {
	if c.Endpoint != "" {
		return c.Endpoint, nil
	}
	return DefaultEndpoint()
}

// DevCall sends a unary development request. A server rejection returns both
// the response and a *DevError.
func (c Client) DevCall(ctx context.Context, req DevRequest) (DevResponse, error) {
	if req.Follow {
		return DevResponse{}, errors.New("use DevStream for a follow request")
	}
	return c.devExchange(ctx, req, nil)
}

// DevStream requests a stream and calls onEvent for each frame, including the
// terminal EOF frame. A callback error or canceled context ends the stream.
// An orderly peer disconnect between frames also ends the stream.
func (c Client) DevStream(ctx context.Context, req DevRequest, onEvent func(DevEvent) error) error {
	if onEvent == nil {
		return errors.New("Dev IPC stream requires an event callback")
	}
	req.Follow = true
	_, err := c.devExchange(ctx, req, onEvent)
	return err
}

func (c Client) devExchange(ctx context.Context, req DevRequest, onEvent func(DevEvent) error) (DevResponse, error) {
	endpoint, err := c.endpoint()
	if err != nil {
		return DevResponse{}, err
	}
	conn, token, err := dial(ctx, endpoint)
	if err != nil {
		return DevResponse{}, contextError(ctx, err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	if token == "" {
		token, err = readDevToken(endpoint)
		if err != nil {
			return DevResponse{}, contextError(ctx, err)
		}
	}
	conn.SetWriteDeadline(time.Now().Add(handshakeTimeout))
	if err := writeMessage(conn, envelope{Token: token, Kind: devKind, DevRequest: &req}); err != nil {
		return DevResponse{}, contextError(ctx, err)
	}

	var response DevResponse
	if err := readJSONFrame(conn, &response, maxDevMessage); err != nil {
		return DevResponse{}, contextError(ctx, err)
	}
	if !response.OK {
		return response, &DevError{Response: response}
	}
	if response.Stream != req.Follow {
		return response, errors.New("BeePlayer returned an unexpected Dev IPC stream state")
	}
	if response.Stream {
		return response, readDevEvents(ctx, conn, onEvent)
	}
	return response, nil
}

func readDevEvents(ctx context.Context, conn io.Reader, onEvent func(DevEvent) error) error {
	for {
		data, err := readFrame(conn, maxDevMessage)
		if err != nil {
			if err == io.EOF {
				if data == nil {
					return ctx.Err()
				}
				return contextError(ctx, io.ErrUnexpectedEOF)
			}
			return contextError(ctx, err)
		}
		var event DevEvent
		if err := json.Unmarshal(data, &event); err != nil {
			return contextError(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := onEvent(event); err != nil {
			return err
		}
		if event.EOF {
			if event.Error != "" {
				return errors.New(event.Error)
			}
			return ctx.Err()
		}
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
