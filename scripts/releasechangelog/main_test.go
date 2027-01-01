package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateAndBumpSemVer(t *testing.T) {
	isPre, err := validateSemVer("2.0.0")
	if err != nil || isPre {
		t.Fatalf("validateSemVer(2.0.0) = (%v, %v), want (false, nil)", isPre, err)
	}
	isPre, err = validateSemVer("2.1.0-beta.1")
	if err != nil || !isPre {
		t.Fatalf("validateSemVer(2.1.0-beta.1) = (%v, %v), want (true, nil)", isPre, err)
	}
	if _, err := validateSemVer("v2.0.0"); err == nil {
		t.Fatal("expected leading v to fail validation")
	}

	cases := []struct {
		base, bump, want string
	}{
		{"2.0.0", "patch", "2.0.1"},
		{"2.0.0", "minor", "2.1.0"},
		{"2.0.0", "major", "3.0.0"},
		{"2.1.0-beta.2", "patch", "2.1.0"},
	}
	for _, tc := range cases {
		got, err := bumpSemVer(tc.base, tc.bump)
		if err != nil || got != tc.want {
			t.Fatalf("bumpSemVer(%q, %q) = (%q, %v), want (%q, nil)", tc.base, tc.bump, got, err, tc.want)
		}
	}
}

func TestParseAndRenderConventionalCommits(t *testing.T) {
	raw := strings.Join([]string{
		"111111111111\x1ffcat(x): ignored? no\x1f",
		"222222222222\x1ffat: none\x1f",
		"333333333333\x1ffeat(ui): add adaptive cinema home (#42)\x1f",
		"444444444444\x1ffix(macos): keep Big Screen on active desktop\x1f",
		"555555555555\x1fperf(playback): reduce 4K60 frame pacing allocations\x1f",
		"666666666666\x1fchore(release): bump version to 2.0.0\x1f",
		"777777777777\x1ffeat(plugin)!: require permission consent on install\x1fBREAKING CHANGE: old unsigned manifests are rejected",
	}, "\x1e")

	entries := parseGitLogRecords(raw)
	if len(entries) != 6 {
		t.Fatalf("got %d entries, want 6 (release bump filtered)", len(entries))
	}

	md := renderCommitsMarkdown(entries, "nexmoe/BeePlayer", true)
	for _, want := range []string{
		"### Breaking Changes",
		"**plugin**: Require permission consent on install.",
		"### Added",
		"**ui**: Add adaptive cinema home. ([#42](https://github.com/nexmoe/BeePlayer/pull/42), [`3333333`](https://github.com/nexmoe/BeePlayer/commit/333333333333))",
		"### Fixed",
		"**macos**: Keep Big Screen on active desktop.",
		"### Performance",
		"**playback**: Reduce 4K60 frame pacing allocations.",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("rendered markdown missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "bump version to 2.0.0") {
		t.Errorf("release bump commit should be excluded:\n%s", md)
	}
}

func TestExtractAndUpsertChangelog(t *testing.T) {
	initial := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- Manual highlight.\n\n## [2.0.0] - 2027-01-01\n\n### Added\n\n- Big Screen Mode.\n"

	sec, ok := extractChangelogSection(initial, "2.0.0")
	if !ok || !strings.Contains(sec, "Big Screen Mode.") {
		t.Fatalf("extractChangelogSection(2.0.0) = (%q, %v)", sec, ok)
	}
	if _, ok := extractChangelogSection(initial, "2.0.1"); ok {
		t.Fatal("2.0.1 should not exist yet")
	}

	unreleased, hasUnreleased := extractChangelogSection(initial, "Unreleased")
	if !hasUnreleased {
		t.Fatal("expected Unreleased section")
	}
	combined := combineUnreleasedAndGenerated(unreleased, "### Fixed\n\n- Auto fix.")
	updated := upsertChangelogSection(initial, "2.0.1", "2027-01-02", combined, true)

	got201, ok := extractChangelogSection(updated, "2.0.1")
	if !ok || !strings.Contains(got201, "Manual highlight.") || !strings.Contains(got201, "Auto fix.") {
		t.Fatalf("updated 2.0.1 section invalid:\n%s", updated)
	}
	if _, stillUnreleased := extractChangelogSection(updated, "Unreleased"); stillUnreleased {
		t.Fatalf("expected Unreleased to be cleared after promotion:\n%s", updated)
	}
	got200, ok := extractChangelogSection(updated, "2.0.0")
	if !ok || !strings.Contains(got200, "Big Screen Mode.") {
		t.Fatalf("existing 2.0.0 section should remain intact:\n%s", updated)
	}
}

func TestBuildReleaseBodyIdempotentAndAssetsTable(t *testing.T) {
	dir := t.TempDir()
	files := map[string]int{
		"beeplayer-2.0.0-arm64.dmg":                       52 * 1024 * 1024,
		"beeplayer-2.0.0-amd64.dmg":                       53 * 1024 * 1024,
		"beeplayer-setup-2.0.0-amd64.exe":                 31 * 1024 * 1024,
		"BeePlayer-2.0.0-windows-arm64-portable.zip":      29 * 1024 * 1024,
		"beeplayer-2.0.0-linux-x86_64.AppImage":           35 * 1024 * 1024,
		"beeplayer_2.0.0_arm64.deb":                       28 * 1024 * 1024,
		"BeePlayer-2.0.0-android-arm64.apk":               41 * 1024 * 1024,
		"beeplayer-darwin-arm64-media-sources.tar.gz":     98 * 1024 * 1024,
		"SHA256SUMS.txt":                                  1024,
		"update-darwin-arm64.json":                        512,
	}
	for name, sz := range files {
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, sz/1024), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	assets, err := scanAssets(dir)
	if err != nil {
		t.Fatal(err)
	}

	first := buildReleaseBody(releaseBodyInput{
		Version:      "2.0.0",
		Tag:          "v2.0.0",
		PrevTag:      "v1.0.0",
		CommitSHA:    "7e80c33f919c8ab7d9a106e5c041981e02580844",
		Repo:         "nexmoe/BeePlayer",
		PrimaryNotes: "### Added\n\n- Big Screen Mode.",
		UsedCurated:  true,
		Assets:       assets,
		ExistingBody: "Welcome to BeePlayer 2.0!",
	})

	for _, want := range []string{
		"Welcome to BeePlayer 2.0!",
		"<!-- beeplayer-release-commit:7e80c33f919c8ab7d9a106e5c041981e02580844 -->",
		"| macOS (DMG) | Apple Silicon (`arm64`) |",
		"| macOS (DMG) | Intel (`x86_64`) |",
		"| Windows (Installer) | x64 (`amd64`) |",
		"| Windows (Portable) | ARM64 (`arm64`) |",
		"| Linux (AppImage) | x64 (`x86_64`) |",
		"| Linux (Debian / Ubuntu) | ARM64 (`arm64`) |",
		"| Android / Android TV (APK) | ARM64 (`arm64-v8a`) |",
		"beeplayer-darwin-arm64-media-sources.tar.gz",
		"https://github.com/nexmoe/BeePlayer/compare/v1.0.0...v2.0.0",
	} {
		if !strings.Contains(first, want) {
			t.Errorf("release body missing %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "update-darwin-arm64.json") {
		t.Errorf("updater metadata should not clutter Downloads table:\n%s", first)
	}

	// Running a second time with the previously generated body must be idempotent.
	second := buildReleaseBody(releaseBodyInput{
		Version:      "2.0.0",
		Tag:          "v2.0.0",
		PrevTag:      "v1.0.0",
		CommitSHA:    "7e80c33f919c8ab7d9a106e5c041981e02580844",
		Repo:         "nexmoe/BeePlayer",
		PrimaryNotes: "### Added\n\n- Big Screen Mode.",
		UsedCurated:  true,
		Assets:       assets,
		ExistingBody: first,
	})
	if strings.Count(second, "Welcome to BeePlayer 2.0!") != 1 || strings.Count(second, managedStartMarker) != 1 {
		t.Fatalf("release body is not idempotent:\n%s", second)
	}
}
