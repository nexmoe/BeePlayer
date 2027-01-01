package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The checked-in .strings files use one quoted assignment per line. Keep the
// cross-platform release check independent of Xcode and the host OS locale.
var stringsEntry = regexp.MustCompile(`^"([a-zA-Z0-9_.]+)"\s*=\s*("(?:[^"\\]|\\.)*")\s*;$`)

func TestApplePermissionTranslations(t *testing.T) {
	t.Run("user understands why BeePlayer requests local network access", func(t *testing.T) {
		// Given the system permission dialog reads InfoPlist.strings.
		for _, locale := range SupportedLanguages {
			// When the system loads the user's preferred localization.
			path := filepath.Join("..", "..", "assets", "apple", locale+".lproj", "InfoPlist.strings")
			text := appleStrings(t, path)["NSLocalNetworkUsageDescription"]
			// Then it explains both uses of local network access.
			if !strings.Contains(text, "BeePlayer") || !strings.Contains(text, "iCloud") {
				t.Errorf("%s: missing local network explanation", path)
			}
		}
	})
}

func appleStrings(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	messages := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		match := stringsEntry.FindStringSubmatch(line)
		if match == nil {
			t.Errorf("%s:%d: malformed string", path, i+1)
			continue
		}
		key := match[1]
		text, err := strconv.Unquote(match[2])
		if _, ok := messages[key]; ok {
			t.Errorf("%s:%d: duplicate key %q", path, i+1, key)
		}
		if err != nil || strings.TrimSpace(text) == "" {
			t.Errorf("%s:%d: invalid or blank %q", path, i+1, key)
		}
		messages[key] = text
	}
	return messages
}
