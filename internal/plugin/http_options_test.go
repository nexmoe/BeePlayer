package plugin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSourceHTTPOptions(t *testing.T) {
	// Given a source which issues a short-lived session and reports a retryable status.
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
			return
		}
		w.Header().Add("Set-Cookie", "first=one; Path=/; HttpOnly")
		w.Header().Add("Set-Cookie", "second=two; Path=/; Secure")
		if r.URL.Path == "/expired" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer s.Close()
	i, err := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{
		BeePlayerAPIVersion: BeePlayerAPIVersionV2,
		Permissions:         []string{PermissionNetwork},
		AllowedDomains:      []string{"127.0.0.1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	t.Run("user can renew a source session without sharing cookies between plugins", func(t *testing.T) {
		// When the plugin opts into inspecting the response, then both cookie lines survive.
		res, err := i.httpRequest("GET", s.URL+"/expired", map[string]any{"includeHeaders": true, "allowHTTPError": true})
		if err != nil {
			t.Fatal(err)
		}
		headers, _ := res["headers"].(map[string]any)
		if res["statusCode"] != 401 || headers["Set-Cookie"] != "first=one; Path=/; HttpOnly\nsecond=two; Path=/; Secure" {
			t.Fatal("response status or cookies missing")
		}
		// Existing calls keep rejecting errors and returning only the original fields.
		if _, err := i.httpRequest("GET", s.URL+"/expired", nil); err == nil {
			t.Error("expected HTTP error")
		}
		if res, err := i.httpRequest("GET", s.URL, nil); err != nil || res["headers"] != nil {
			t.Fatal("unexpected headers or error")
		}
	})
	t.Run("user can limit the wait for one unresponsive site", func(t *testing.T) {
		// When one server stalls, then its request terminates at the requested deadline.
		options, err := i.Eval("({timeoutMs: 30})")
		if err != nil {
			t.Fatal(err)
		}
		_, err = i.httpRequest("GET", s.URL+"/slow", options.(map[string]any))
		if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
			t.Fatalf("request error %v", err)
		}
	})
}
