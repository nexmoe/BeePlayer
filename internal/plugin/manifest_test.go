package plugin

import (
	"strings"
	"testing"
)

func TestManifestAndDomainPolicy(t *testing.T) {
	t.Run("user reads a BeePlayer manifest and accesses only allowed hosts", func(t *testing.T) {
		// Given a BeePlayer manifest with a wildcard domain and network permission.
		m, err := ParseManifest(strings.NewReader(`{"beeplayerApiVersion":1,"name":"Example","identifier":"org.example.plugin","version":"1","author":{"name":"A"},"entry":"main.js","permissions":["network-request"],"allowedDomains":["*.example.com"],"subtitleProviders":[{"id":"x","name":"X"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		// When the plugin requests hosts within and outside that domain.
		// Then only proper subdomains are allowed, and the provider declaration survives.
		if !m.AllowsNetwork("https://video.example.com/a") || m.AllowsNetwork("https://example.com") || m.AllowsNetwork("https://badexample.com") || m.AllowsNetwork("file://video.example.com/a") {
			t.Fatal("network policy mismatch")
		}
		if len(m.SubProviders) != 1 || m.SubProviders[0]["id"] != "x" {
			t.Fatal("provider not parsed")
		}
	})
	t.Run("user cannot access network without permission", func(t *testing.T) {
		// Given an unrestricted domain list but no network permission.
		m := Manifest{AllowedDomains: []string{"*"}}
		// When a plugin attempts to use HTTPS, then it is denied.
		if m.AllowsNetwork("https://example.com") {
			t.Fatal("permission bypass")
		}
	})
}
