package ytdlp

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestResolverReleaseLive(t *testing.T) {
	if os.Getenv("BEEPLAYER_LIVE_YTDLP_INSTALL") != "1" {
		t.Skip("set BEEPLAYER_LIVE_YTDLP_INSTALL=1 to check GitHub")
	}
	t.Run("user resolves the release asset metadata over HTTPS", func(t *testing.T) {
		// Given the public yt-dlp releases endpoint.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// When the user checks the latest macOS build, then GitHub returns a
		// versioned asset with a SHA-256 digest.
		release, err := resolveYTDLPRelease(ctx, nil, "yt-dlp_macos")
		if isLiveNetworkUnavailable(err) {
			t.Skipf("unable to connect to GitHub: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("resolved yt-dlp %s (%s)", release.version, release.url)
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

// surface: GitHub release download, integrity verification and native execution.
func TestYTDLPLiveInstall(t *testing.T) {
	t.Run("user installs and runs a verified yt-dlp release", func(t *testing.T) {
		if os.Getenv("BEEPLAYER_LIVE_YTDLP_INSTALL") != "1" {
			t.Skip("set BEEPLAYER_LIVE_YTDLP_INSTALL=1 to download and run yt-dlp")
		}
		// Given a clean app directory and access to the GitHub release.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		manager := Manager{DataDir: t.TempDir()}
		// When the user installs yt-dlp, then the verified native executable
		// reports the release version from that directory.
		path, err := manager.DownloadLatest(ctx, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		status := manager.StatusContext(ctx)
		if !status.Installed || status.Path != path || !ytdlpVersionPattern.MatchString(status.Version) {
			t.Fatalf("installed status = %+v, path = %q", status, path)
		}
		t.Logf("installed and ran yt-dlp %s", status.Version)
	})
}
