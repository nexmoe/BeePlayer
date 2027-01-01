package subtitle

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// surface: the three public HTTPS endpoints, without test transports.
func TestOnlineProvidersLive(t *testing.T) {
	if os.Getenv("BEEPLAYER_LIVE_SUBTITLE_TEST") != "1" {
		t.Skip("set BEEPLAYER_LIVE_SUBTITLE_TEST=1 to check the public services")
	}
	credential := func(name, rejected string) string {
		if value := os.Getenv(name); value != "" {
			return value
		}
		return rejected
	}
	media := filepath.Join(t.TempDir(), "Sintel.bin")
	if err := os.WriteFile(media, make([]byte, 150000), 0600); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []Provider{
		NewOpenSubProvider("", credential("OPENSUBTITLES_API_KEY", "beeplayer-live-test-invalid"), "", nil),
		NewShooterProvider("", nil),
		NewAssrtProvider("", credential("ASSRT_API_TOKEN", "00000000000000000000000000000000"), nil),
	} {
		t.Run("user searches "+provider.ID()+" over HTTPS", func(t *testing.T) {
			// Given the real service with the user's credential or an invalid probe credential.
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			// When the user searches for a subtitle using the provider client.
			results, err := provider.Search(ctx, SearchRequest{Query: "sintel", MediaPath: media})
			// Then a search response or a documented authentication failure is interpreted.
			if err == nil {
				t.Logf("search response parsed, %d results", len(results))
				return
			}
			var httpErr *HTTPError
			var assrtErr *AssrtError
			switch {
			case errors.As(err, &httpErr) && (httpErr.Status == 401 || httpErr.Status == 403 || httpErr.Status == 429):
				t.Log(err)
			case errors.As(err, &assrtErr) && (assrtErr.Status == 20001 || assrtErr.Status == 30900):
				t.Log(err)
			case provider.ID() == AssrtID && os.Getenv("ASSRT_API_TOKEN") == "" &&
				errors.As(err, &httpErr) && httpErr.Status == 400:
				t.Logf("Assrt responded to the invalid-token probe: %v", httpErr)
			case isLiveNetworkUnavailable(err):
				t.Skipf("unable to connect to %s: %v", provider.ID(), err)
			default:
				t.Fatal(err)
			}
		})
	}

}

// surface: the documented public SubVault search and download API.
func TestSubVaultLive(t *testing.T) {
	if os.Getenv("BEEPLAYER_LIVE_SUBTITLE_TEST") != "1" {
		t.Skip("set BEEPLAYER_LIVE_SUBTITLE_TEST=1 to check the public service")
	}
	t.Run("user downloads a matching English subtitle without an account", func(t *testing.T) {
		// Given an episodic title indexed by SubVault.
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()
		provider := NewSubVaultProvider("", nil)
		// When the user searches by the title and episode and downloads a match.
		candidates, err := provider.Search(ctx, SearchRequest{Title: "The Last of Us", Season: 1, Episode: 1,
			HasSeason: true, HasEpisode: true, Languages: []string{"en"}})
		if err != nil || len(candidates) == 0 {
			t.Fatalf("found %d candidates: %v", len(candidates), err)
		}
		files, err := provider.Download(ctx, candidates[0])
		if err != nil || len(files) != 1 {
			t.Fatalf("downloaded %d files: %v", len(files), err)
		}
		// Then the returned file parses to timed subtitle dialogue.
		cues, err := ParseTranscript(files[0].Data, ".srt", "auto", "en")
		if err != nil || len(cues) == 0 || cues[0].EndMs <= cues[0].StartMs {
			t.Fatalf("downloaded text is not a timed subtitle: %v", err)
		}
	})
}

func isLiveNetworkUnavailable(err error) bool {
	var dnsErr *net.DNSError
	var netErr net.Error
	return errors.As(err, &dnsErr) || (errors.As(err, &netErr) && netErr.Timeout()) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH)
}
