package harness

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func (s *Service) SaveImageAttachment(ctx context.Context, threadID, name string, data []byte) (ImageAttachment, error) {
	a, err := s.saveImage(ctx, threadID, "", name, "", data, 0)
	return ImageAttachment{ID: a.ID, Name: a.Name, MediaType: a.MediaType, FilePath: a.FilePath, Width: a.Width, Height: a.Height}, err
}
func (s *Service) saveImage(ctx context.Context, threadID, runID, name, mediaType string, data []byte, sec float64) (Artifact, error) {
	if len(data) > 20<<20 || !filepath.IsLocal(threadID) || filepath.Base(threadID) != threadID || threadID == "." {
		return Artifact{}, errors.New("invalid image attachment")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Artifact{}, err
	}
	if mediaType == "" {
		mediaType = http.DetectContentType(data)
	}
	if mediaType != "image/"+format || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 32768 || cfg.Height > 32768 {
		return Artifact{}, errors.New("invalid image format or dimensions")
	}
	dir := filepath.Join(s.ArtifactsDir, threadID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Artifact{}, err
	}
	id := rand.Text()
	path := filepath.Join(dir, id+"."+format)
	a := Artifact{ID: id, ThreadID: threadID, RunID: runID, Name: filepath.Base(name), FilePath: path, Kind: "image", StartSec: sec, EndSec: sec, MediaType: mediaType, Width: cfg.Width, Height: cfg.Height, CreatedAt: time.Now().UTC()}
	if err = os.WriteFile(path, data, 0600); err == nil {
		err = s.Store.PutArtifact(ctx, a)
	}
	if err != nil {
		os.Remove(path)
		return Artifact{}, err
	}
	return a, nil
}

func (s *Service) SaveFrame(ctx context.Context, threadID, runID string, sec float64, data []byte) (Artifact, error) {
	return s.saveImage(ctx, threadID, runID, "frame.png", "image/png", data, sec)
}
