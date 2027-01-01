package subtitle

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const shooterEndpoint = "https://www.shooter.cn/api/subapi.php"

type ShooterProvider struct {
	endpoint string
	client   *http.Client
}

// NewShooterProvider accepts the full Shooter API endpoint, including its path.
func NewShooterProvider(endpoint string, client *http.Client) *ShooterProvider {
	if endpoint == "" {
		endpoint = shooterEndpoint
	}
	return &ShooterProvider{endpoint: endpoint, client: client}
}

func (*ShooterProvider) ID() string                   { return ShooterID }
func (*ShooterProvider) Name() string                 { return "shooter.cn" }
func (*ShooterProvider) Origin() Origin               { return BuiltinOrigin }
func (*ShooterProvider) LoggedIn() bool               { return false }
func (*ShooterProvider) Logout(context.Context) error { return nil }

func (p *ShooterProvider) Search(ctx context.Context, r SearchRequest) ([]Candidate, error) {
	media := localMediaPath(r.MediaPath)
	if media == "" {
		return nil, errors.New("Shooter requires a local media file")
	}
	hash, err := ShooterHash(media)
	if err != nil {
		return nil, err
	}
	body := formBody(url.Values{"filehash": {hash}, "pathinfo": {filepath.Base(media)}, "format": {"json"}})
	headers := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}, "Accept": {"application/json"}}
	data, err := requestBytes(ctx, p.client, http.MethodPost, p.endpoint, body, headers)
	if err != nil {
		return nil, err
	}
	var response []struct {
		Description string `json:"Desc"`
		Delay       int    `json:"Delay"`
		Files       []struct {
			Ext  string `json:"Ext"`
			Link string `json:"Link"`
		} `json:"Files"`
	}
	// Shooter sends a binary sentinel instead of JSON for some no-match responses.
	if len(data) == 1 && (data[0] == 0xff || data[0] == 0) {
		return nil, nil
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil, nil
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("decode Shooter search: %w", err)
	}
	var candidates []Candidate
	title := strings.TrimSuffix(filepath.Base(media), filepath.Ext(media))
	for i, item := range response {
		result := Candidate{ProviderID: p.ID(), ID: strconv.Itoa(i + 1), Name: title,
			Description: item.Description, Delay: time.Duration(item.Delay) * time.Millisecond, HashMatch: true}
		names := make(map[string]int)
		for _, file := range item.Files {
			if file.Link == "" {
				continue
			}
			ext := strings.TrimPrefix(safeFileName(file.Ext), ".")
			name := title
			if ext != "" {
				name += "." + ext
			}
			names[name]++
			if count := names[name]; count > 1 {
				name = fmt.Sprintf("%s-%d%s", title, count, filepath.Ext(name))
			}
			result.Files = append(result.Files, RemoteFile{Name: name, URL: file.Link})
		}
		if len(result.Files) > 0 {
			candidates = append(candidates, result)
		}
	}
	return candidates, nil
}

func (p *ShooterProvider) Download(ctx context.Context, c Candidate) ([]DownloadedFile, error) {
	if err := matchProvider(p, c); err != nil {
		return nil, err
	}
	return downloadFiles(ctx, p.client, p.endpoint, c.Files, c.Delay)
}

// ShooterHash forms the file fingerprint mandated by the Shooter API.
func ShooterHash(path string) (string, error) {
	const chunk = 4096
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	if !info.Mode().IsRegular() || size < 3*chunk {
		return "", ErrMediaTooSmall
	}
	buffer := make([]byte, chunk)
	parts := make([]string, 0, 4)
	for _, offset := range []int64{chunk, size / 3 * 2, size / 3, size - 2*chunk} {
		if _, err := file.ReadAt(buffer, offset); err != nil {
			return "", err
		}
		parts = append(parts, fmt.Sprintf("%x", md5.Sum(buffer)))
	}
	return strings.Join(parts, ";"), nil
}
