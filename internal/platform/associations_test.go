package platform

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/config"
)

func TestFileAssociationOptionalInterface(t *testing.T) {
	if _, ok := NewPlatformExtras().(FileAssociationExtras); !ok {
		t.Fatal("native extras lack file association capability")
	}
	legacy := struct{ PlatformExtras }{NewPlatformExtras()}
	for _, err := range []error{
		ApplyFileAssociations(legacy, FileAssociationRequest{}),
		RefreshFileIcons(legacy),
		OpenDefaultAppsSettings(legacy),
	} {
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("legacy platform error = %v", err)
		}
	}
	if got := QueryDefaultExtensions(legacy, []string{".MKV", "../invalid"}); !maps.Equal(got, map[string]bool{"mkv": false}) {
		t.Fatalf("legacy query = %v", got)
	}

	mock := &mockFileAssociationExtras{PlatformExtras: legacy}
	if got := QueryDefaultExtensions(mock, []string{".MKV", "mkv", "mp3", "../bad"}); !maps.Equal(got, map[string]bool{"mkv": true, "mp3": false}) {
		t.Fatalf("queried defaults = %v", got)
	}
	if !slices.Equal(mock.calls, []string{"read mkv", "read mp3"}) {
		t.Fatalf("query side effects = %v", mock.calls)
	}
	if err := ApplyFileAssociations(mock, FileAssociationRequest{Extensions: []string{"mp4"}}); err != nil {
		t.Fatal(err)
	}
	if err := RefreshFileIcons(mock); err != nil {
		t.Fatal(err)
	}
	if err := OpenDefaultAppsSettings(mock); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mock.calls[2:], []string{"apply mp4", "refresh", "settings"}) {
		t.Fatalf("dispatch = %v", mock.calls)
	}
}

type mockFileAssociationExtras struct {
	PlatformExtras
	calls []string
}

func (m *mockFileAssociationExtras) ApplyFileAssociations(req FileAssociationRequest) error {
	m.calls = append(m.calls, "apply "+req.Extensions[0])
	return nil
}

func (m *mockFileAssociationExtras) RefreshFileIcons() error {
	m.calls = append(m.calls, "refresh")
	return nil
}

func (m *mockFileAssociationExtras) OpenDefaultAppsSettings() error {
	m.calls = append(m.calls, "settings")
	return nil
}

func (m *mockFileAssociationExtras) QueryDefaultExtensions(exts []string) map[string]bool {
	return queryNormalizedExtensions(exts, func(ext string) bool {
		m.calls = append(m.calls, "read "+ext)
		return ext == "mkv"
	})
}

func TestFileAssociationRequestValidation(t *testing.T) {
	req := FileAssociationRequest{
		Extensions: []string{" .MP4 ", "mp4", "M3U"},
		CustomExtensions: []config.CustomFileAssociation{
			{Extension: ".Movie-X+1", Description: "Alternate video", IconStyle: "minimal"},
			{Extension: "mOvIe-X+1", Description: "Duplicate"},
			{Extension: "mp4", Description: "MP4 override"},
		},
		FolderContextMenu: true, ShowPlayMenu: true,
		AutoPlay: config.AutoPlayOptions{BluRay: true},
	}
	got, err := normalizeAssociationRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	wantCustom := []config.CustomFileAssociation{
		{Extension: "movie-x+1", Description: "Alternate video", IconStyle: "minimal"},
		{Extension: "mp4", Description: "MP4 override"},
	}
	if !slices.Equal(got.Extensions, []string{"m3u", "movie-x+1", "mp4"}) ||
		!slices.Equal(got.CustomExtensions, wantCustom) ||
		!got.FolderContextMenu || !got.ShowPlayMenu || got.ShowPlaylistMenu || !got.AutoPlay.BluRay {
		t.Fatalf("normalized request = %+v", got)
	}
	if req.CustomExtensions[0].Extension != ".Movie-X+1" || req.Extensions[0] != " .MP4 " {
		t.Fatalf("input changed to %+v", req)
	}

	for _, invalid := range []FileAssociationRequest{
		{Extensions: []string{"mp4", "../bad"}},
		{Extensions: []string{"mp4"}, CustomExtensions: []config.CustomFileAssociation{{Extension: "+bad"}}},
		{CustomExtensions: []config.CustomFileAssociation{{Extension: "abc", Description: "bad\x00description"}}},
	} {
		if err := ApplyFileAssociations(NewPlatformExtras(), invalid); err == nil || errors.Is(err, ErrUnsupported) {
			t.Fatalf("validation did not reject %+v: %v", invalid, err)
		}
	}
}
