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

func isLiveNetworkUnavailable(err error) bool {
	var dnsErr *net.DNSError
	var netErr net.Error
	return errors.As(err, &dnsErr) || (errors.As(err, &netErr) && netErr.Timeout()) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH)
}
