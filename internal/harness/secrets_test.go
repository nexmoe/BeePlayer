package harness

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
)

func TestMemorySecrets(t *testing.T) {
	var store MemorySecrets
	if _, err := store.Get("missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing secret: %v", err)
	}
	check(t, store.Delete("missing"))
	if err := store.Set("empty", nil); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("empty value: %v", err)
	}
	input := []byte("private")
	check(t, store.Set("ref", input))
	input[0] = 'X'
	got := must(t, func() ([]byte, error) { return store.Get("ref") })
	if !bytes.Equal(got, []byte("private")) {
		t.Fatalf("Set retained caller's buffer: %q", got)
	}
	got[0] = 'X'
	again := must(t, func() ([]byte, error) { return store.Get("ref") })
	if !bytes.Equal(again, []byte("private")) {
		t.Fatalf("Get returned a shared buffer: %q", again)
	}
	check(t, store.Delete("ref"))
	if _, err := store.Get("ref"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("secret after deletion: %v", err)
	}
}

func TestMemorySecretsConcurrent(t *testing.T) {
	var store MemorySecrets
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			ref := fmt.Sprintf("key-%d", i)
			if err := store.Set(ref, []byte(ref)); err != nil {
				t.Error(err)
				return
			}
			got, err := store.Get(ref)
			if err != nil || string(got) != ref {
				t.Errorf("concurrent Get(%q) = %q, %v", ref, got, err)
			}
			if err := store.Delete(ref); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestRedactSecrets(t *testing.T) {
	values := []string{"", "secret", "secret-token", "关键"}
	input := "failed: secret-token, secret, 关键, secret-token; keep AUTH"
	got := RedactSecrets(input, values)
	if want := "failed: [REDACTED], [REDACTED], [REDACTED], [REDACTED]; keep AUTH"; got != want {
		t.Fatalf("redaction = %q, want %q", got, want)
	}
	if strings.Join(values, ",") != ",secret,secret-token,关键" {
		t.Fatalf("redaction reordered the input: %v", values)
	}
	if got := RedactSecrets(input, []string{""}); got != input {
		t.Fatalf("empty values changed text: %q", got)
	}
}
