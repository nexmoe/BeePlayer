package app

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestUserStreamsMediaOnce(t *testing.T) {
	// Given a user's input stream, when the player requests its loopback URL,
	// then it receives the bytes, and a second request cannot consume the stream.
	stream, err := newInputStream(strings.NewReader("media bytes"))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	res, err := http.Get(stream.url)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || string(data) != "media bytes" {
		t.Fatalf("status=%d body=%q", res.StatusCode, data)
	}
	res, err = http.Get(stream.url)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusGone {
		t.Fatalf("second request status %d", res.StatusCode)
	}
}
