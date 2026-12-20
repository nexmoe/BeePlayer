package ffmpeg

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestMediaDirsFindsRepositoryDeps(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	platformDeps := filepath.Join(repo, "deps", platform)
	sharedDeps := filepath.Join(repo, "deps", "lib")
	for _, dir := range []string{platformDeps, sharedDeps} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	exePath := filepath.Join(repo, ".mygo", "dev", "darwin-arm64", "BeePlayer Dev.app", "Contents", "MacOS", "BeePlayer Dev")
	root := filepath.VolumeName(repo) + string(filepath.Separator)
	check := func(t *testing.T, exePath, cwd string) {
		t.Helper()
		dirs := mediaSearchDirs(exePath, cwd)
		platformIndex := slices.Index(dirs, platformDeps)
		if platformIndex < 0 || platformIndex >= slices.Index(dirs, sharedDeps) {
			t.Fatalf("expected %s followed by %s in %v", platformDeps, sharedDeps, dirs)
		}
		seen := make(map[string]bool)
		for _, dir := range dirs {
			if seen[dir] {
				t.Fatalf("duplicate directory %s in %v", dir, dirs)
			}
			seen[dir] = true
		}
	}

	t.Run("dev bundle with root working directory", func(t *testing.T) {
		check(t, exePath, root)
	})
	t.Run("nested working directory", func(t *testing.T) {
		check(t, "", filepath.Join(repo, "internal", "player", "test", "nested"))
	})
	t.Run("overlapping ancestors", func(t *testing.T) {
		check(t, exePath, filepath.Join(repo, "internal", "player"))
	})
	t.Run("symlinked executable", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Dir(exePath), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exePath, nil, 0600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "beeplayer")
		if err := os.Symlink(exePath, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("creating symlinks is unavailable: %v", err)
			}
			t.Fatal(err)
		}
		check(t, link, root)
	})
}
