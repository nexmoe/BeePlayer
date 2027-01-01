package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

const maxPluginReadmeBytes = 256 << 10

func readPluginReadme(r io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxPluginReadmeBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPluginReadmeBytes || !utf8.Valid(data) {
		return "", errors.New("plugin README is too large or is not UTF-8")
	}
	return strings.TrimSpace(strings.TrimPrefix(string(data), "\uFEFF")), nil
}

// Readme reads the default README from the installed bundle or development directory.
func (p *ManagedPlugin) Readme() string {
	return p.ReadmeIn("")
}

// ReadmeIn reads the best matching localized README for locale from the
// installed bundle or development directory, falling back to the default README.
func (p *ManagedPlugin) ReadmeIn(locale string) string {
	if p == nil || p.Root == "" && p.assets == nil {
		return ""
	}
	root, err := openBundleRoot(p.Root, p.assets)
	if err != nil {
		return ""
	}
	defer root.Close()
	return pluginReadmeForLocale(root, locale, p.Manifest.I18n)
}

func readmeLocaleCandidates(locale string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(tag string) {
		tag = strings.TrimSpace(strings.ReplaceAll(tag, "_", "-"))
		if tag == "" || !localeTag.MatchString(tag) {
			return
		}
		key := strings.ToLower(tag)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, tag)
	}
	tag := strings.TrimSpace(strings.ReplaceAll(locale, "_", "-"))
	if tag == "" || !localeTag.MatchString(tag) {
		return nil
	}
	add(tag)
	lower := strings.ToLower(tag)
	switch {
	case lower == "zh-hans" || strings.HasPrefix(lower, "zh-hans-") || lower == "zh-cn" || lower == "zh-sg":
		add("zh-Hans")
		add("zh-CN")
		add("zh")
	case lower == "zh-hant" || strings.HasPrefix(lower, "zh-hant-") || lower == "zh-tw" || lower == "zh-hk" || lower == "zh-mo":
		add("zh-Hant")
		add("zh-TW")
		add("zh-HK")
		add("zh")
	}
	for cur := tag; cur != ""; {
		idx := strings.LastIndexByte(cur, '-')
		if idx < 0 {
			break
		}
		cur = cur[:idx]
		add(cur)
	}
	return out
}

func localizedReadmeNames(tag string) []string {
	var names []string
	variants := []string{tag}
	if strings.Contains(tag, "-") {
		variants = append(variants, strings.ReplaceAll(tag, "-", "_"))
	}
	for _, v := range variants {
		names = append(names,
			"README."+v+".md",
			"README."+v+".markdown",
			"README."+v+".txt",
			"README_"+v+".md",
			"README-"+v+".md",
		)
	}
	return names
}

var defaultReadmeNames = []string{"README.md", "README.markdown", "README.txt", "README"}

func readFirstMatchingReadme(files fs.FS, dir string, wanted []string) string {
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return ""
	}
	for _, target := range wanted {
		for _, entry := range entries {
			if !strings.EqualFold(entry.Name(), target) {
				continue
			}
			name := entry.Name()
			if dir != "." {
				name = path.Join(dir, name)
			}
			info, err := fs.Stat(files, name)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			file, err := files.Open(name)
			if err != nil {
				continue
			}
			text, _ := readPluginReadme(file)
			_ = file.Close()
			if text != "" {
				return text
			}
		}
	}
	return ""
}

func readLocalizedReadmeInFS(files fs.FS, i18nDir string, tags []string) string {
	for _, tag := range tags {
		wanted := localizedReadmeNames(tag)
		if text := readFirstMatchingReadme(files, ".", wanted); text != "" {
			return text
		}
		if text := readFirstMatchingReadme(files, i18nDir, wanted); text != "" {
			return text
		}
	}
	return ""
}

func pluginReadmeForLocale(files fs.FS, locale string, i18nCfg I18n) string {
	i18nDir := strings.TrimSpace(i18nCfg.Dir)
	if i18nDir == "" || !fs.ValidPath(i18nDir) || strings.ContainsAny(i18nDir, ":\\") {
		i18nDir = "locales"
	}
	if text := readLocalizedReadmeInFS(files, i18nDir, readmeLocaleCandidates(locale)); text != "" {
		return text
	}
	if text := readFirstMatchingReadme(files, ".", defaultReadmeNames); text != "" {
		return text
	}
	if i18nCfg.DefaultLocale != "" {
		if text := readLocalizedReadmeInFS(files, i18nDir, readmeLocaleCandidates(i18nCfg.DefaultLocale)); text != "" {
			return text
		}
	}
	return ""
}

func pluginReadme(files fs.FS) string {
	return pluginReadmeForLocale(files, "", I18n{})
}

func (s StoreClient) BundledReadme(entry StoreEntry) string {
	return s.BundledReadmeIn(entry, "")
}

// BundledReadmeIn reads the best matching localized README for locale from a
// bundled .beeplugin archive, falling back to the default README.
func (s StoreClient) BundledReadmeIn(entry StoreEntry, locale string) string {
	if s.BundledPackages == nil || entry.Bundle == "" {
		return ""
	}
	data, err := fs.ReadFile(s.BundledPackages, entry.Bundle)
	if err != nil {
		return ""
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ""
	}
	var i18nCfg I18n
	if f, err := archive.Open("Info.json"); err == nil {
		if m, err := ParseManifest(f); err == nil {
			i18nCfg = m.I18n
		}
		_ = f.Close()
	}
	return pluginReadmeForLocale(archive, locale, i18nCfg)
}

// FetchReadme retrieves the default-branch README for a GitHub plugin.
func (s StoreClient) FetchReadme(ctx context.Context, repository string) (string, error) {
	return s.FetchReadmeIn(ctx, repository, "")
}

// FetchReadmeIn retrieves a localized README for locale from a GitHub plugin
// repository when available, falling back to the repository's default README.
func (s StoreClient) FetchReadmeIn(ctx context.Context, repository, locale string) (string, error) {
	slug, ok := GitHubRepoSlug(repository)
	if !ok {
		return "", nil
	}
	if candidates := readmeLocaleCandidates(locale); len(candidates) > 0 {
		if text, ok := s.fetchGitHubLocalizedReadme(ctx, slug, candidates); ok {
			return text, nil
		}
	}
	return s.fetchGitHubRaw(ctx, s.githubAPIBase()+"/repos/"+slug+"/readme")
}

func (s StoreClient) fetchGitHubLocalizedReadme(ctx context.Context, slug string, candidates []string) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.githubAPIBase()+"/repos/"+slug+"/contents", nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := s.client().Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", false
	}
	var entries []struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Type string `json:"type"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&entries); err != nil {
		return "", false
	}
	for _, tag := range candidates {
		for _, wanted := range localizedReadmeNames(tag) {
			for _, entry := range entries {
				if entry.Type != "file" || !strings.EqualFold(entry.Name, wanted) {
					continue
				}
				targetPath := entry.Path
				if targetPath == "" {
					targetPath = entry.Name
				}
				endpoint := s.githubAPIBase() + "/repos/" + slug + "/contents/" + url.PathEscape(targetPath)
				text, err := s.fetchGitHubRaw(ctx, endpoint)
				if err == nil && text != "" {
					return text, true
				}
			}
		}
	}
	return "", false
}

func (s StoreClient) fetchGitHubRaw(ctx context.Context, endpoint string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	res, err := s.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if res.StatusCode != http.StatusOK {
		return "", errors.New(res.Status)
	}
	return readPluginReadme(res.Body)
}
