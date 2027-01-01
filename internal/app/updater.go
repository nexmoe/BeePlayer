package app

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/logger"
	"github.com/nexmoe/BeePlayer/internal/netutil"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	updateRepository = "nexmoe/BeePlayer"
	gitHubAPI        = "https://api.github.com"
)

//go:embed assets/beeplayer.png
var updateIcon []byte

// UpdateController connects BeePlayer preferences and commands to MyGo's updater.
type UpdateController struct {
	disabled bool
	config   *config.Store
	version  string

	mu            sync.Mutex
	lastChecks    bool
	lastDownloads bool
	client        atomic.Pointer[http.Client]
	checking      atomic.Bool
	rolledBack    string

	// Main thread only. Keep the untranslated result across locale changes.
	status         updateStatus
	onStatusChange func()
}

type updateStatus struct {
	key, value string
}

func (s updateStatus) label() string {
	if s.key == "" {
		return i18n.T("menu.app.notChecked")
	}
	return i18n.Tf(s.key, map[string]any{"value": s.value})
}

func (a *Application) configureUpdater(version string) *UpdateController {
	return a.configureUpdaterForPlatform(version, platform.IsMobile())
}

func (a *Application) configureUpdaterForPlatform(version string, mobile bool) *UpdateController {
	controller := &UpdateController{config: a.Config, version: version, disabled: mobile}
	if mobile {
		return controller
	}
	mygo.Use(updater.New(controller.updaterOptions()))
	a.updatePrefOff = controller.bindPreferences()
	mygo.App.WhenReady(func() {
		if v := mygo.Updater.RolledBack(); v != "" {
			controller.mu.Lock()
			controller.rolledBack = v
			controller.mu.Unlock()
			logger.Default().Logf(logger.General, logger.LevelWarning, "BeePlayer reverted update %s after it failed to start", v)
		}
	})
	return controller
}

// RolledBackVersion reports the version MyGo reverted at this start.
func (u *UpdateController) RolledBackVersion() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rolledBack
}

func (u *UpdateController) updaterOptions() updater.Options {
	cfg := u.config
	hours := 24
	if err := cfg.JSON(config.KeyAutoUpdateIntervalHours, &hours); err != nil {
		hours = 24
	}
	return updater.Options{
		Interval:               time.Duration(min(168, max(1, hours))) * time.Hour,
		DisableAutomaticChecks: !cfg.Bool(config.KeyAutoCheckUpdates),
		OfferRelaunch:          true,
		Icon:                   updateIcon,
		ErrorDetail: func(err error) string {
			logger.Default().Logf(logger.General, logger.LevelWarning, "software update: %v", err)
			if updater.AvailableVersion() == "" {
				u.setStatus(updateStatus{key: "menu.app.updateFailed"})
			}
			return i18n.T("win.about.updateRetry")
		},
	}
}

func (u *UpdateController) setStatus(status updateStatus) {
	mygo.RunOnMain(func() {
		u.status = status
		if u.onStatusChange != nil {
			u.onStatusChange()
		}
	})
}

// watchStatus connects both manual release lookups and MyGo's background
// checks to the desktop menus. MyGo persists the timestamp, not the result.
func (u *UpdateController) watchStatus(refresh func()) func() {
	u.onStatusChange = refresh
	if !mygo.Updater.Enabled() {
		return func() { u.onStatusChange = nil }
	}
	last, available := updater.LastCheck(), updater.AvailableVersion()
	showResult := func(checked time.Time, version string) {
		switch {
		case version != "":
			u.setStatus(updateStatus{"menu.app.updateAvailable", version})
		case !checked.Equal(last):
			u.setStatus(updateStatus{key: "settings.about.upToDate"})
		case !checked.IsZero() && u.status.key != "menu.app.updateFailed":
			// At startup or after skipping a release, only the time is known.
			u.setStatus(updateStatus{"menu.app.lastChecked", checked.Local().Format("2006-01-02 15:04")})
		}
		last, available = checked, version
	}
	showResult(last, available)
	offChange := updater.OnChange(func() {
		checked, version := updater.LastCheck(), updater.AvailableVersion()
		if !checked.Equal(last) || version != available {
			showResult(checked, version)
		}
	})
	offInstalled := updater.OnInstalled(func() {
		u.setStatus(updateStatus{key: "menu.app.updateReady"})
	})
	return func() {
		offChange()
		offInstalled()
		u.onStatusChange = nil
	}
}

func (u *UpdateController) refreshHTTPClient() {
	client := netutil.NewClient(0)
	updater.SetHTTPClient(client)
	if previous := u.client.Swap(client); previous != nil {
		previous.CloseIdleConnections()
	}
}

// CheckForUpdates opens MyGo's native updater when this installation supports it.
// Other installations can inspect the release on GitHub without installing it.
func (u *UpdateController) CheckForUpdates() {
	if u.disabled || platform.IsMobile() {
		return
	}
	if mygo.Updater.Enabled() {
		updater.CheckForUpdates()
		return
	}
	if !mygo.App.IsReady() || !u.checking.CompareAndSwap(false, true) {
		return
	}
	u.setStatus(updateStatus{key: "win.about.checkingUpdates"})
	go func() {
		defer u.checking.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		release, err := u.CheckLatestGitHubRelease(ctx)
		opts := mygo.MessageOptions{Title: i18n.T("win.about.checkUpdates"), Type: mygo.MessageInfo}
		var result updateStatus
		switch {
		case err != nil:
			result.key = "menu.app.updateFailed"
			logger.Default().Logf(logger.General, logger.LevelWarning, "check GitHub releases: %v", err)
			opts.Type = mygo.MessageError
			opts.Detail = i18n.T("win.about.updateRetry")
		case release == nil:
			result.key = "menu.app.noRelease"
		case !release.Newer:
			result.key = "settings.about.upToDate"
		default:
			result = updateStatus{"menu.app.updateAvailable", release.Version}
			opts.Detail = i18n.T("win.about.releaseDetails")
			opts.Buttons = []string{i18n.T("win.about.viewRelease"), i18n.T("common.close")}
			opts.DefaultButton, opts.CancelButton = 1, 1
		}
		u.setStatus(result)
		opts.Message = result.label()
		if answer, err := mygo.Dialog.Message(opts); err == nil && len(opts.Buttons) > 0 && answer.Button == 0 {
			address := "https://github.com/" + updateRepository + "/releases/tag/" + url.PathEscape(release.TagName)
			if err := mygo.Shell.OpenExternal(address); err != nil {
				logger.Default().Logf(logger.General, logger.LevelWarning, "open release page: %v", err)
			}
		}
	}()
}

// CheckLatestGitHubRelease returns metadata for the latest stable GitHub release.
func (u *UpdateController) CheckLatestGitHubRelease(ctx context.Context) (*GitHubRelease, error) {
	if u.disabled || platform.IsMobile() {
		return nil, errors.ErrUnsupported
	}
	client := u.client.Load()
	if client == nil {
		client = netutil.NewClient(0)
		defer client.CloseIdleConnections()
	}
	return CheckGitHubRelease(ctx, updateRepository, u.version, client)
}

// GitHubRelease describes the newest eligible published release, even when the
// current version is already up to date.
type GitHubRelease struct {
	TagName    string `json:"tag_name"`
	Name       string `json:"name"`
	HTMLURL    string `json:"html_url"`
	Body       string `json:"body"`
	Prerelease bool   `json:"prerelease"`
	Draft      bool   `json:"draft"`
	Version    string `json:"-"`
	Newer      bool   `json:"-"`
}

var (
	repositoryPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_.-]+$`)
	semverPattern     = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-([0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*))?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

// CheckGitHubRelease checks GitHub's release metadata for the latest stable
// release. A nil release means no stable release is available. An unversioned
// development build can use "dev" or an empty currentVersion to see the latest
// release.
func CheckGitHubRelease(ctx context.Context, repo, currentVersion string, client *http.Client) (*GitHubRelease, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !repositoryPattern.MatchString(repo) || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid GitHub repository %q", repo)
	}
	current, valid := parseReleaseVersion(currentVersion)
	if !valid && currentVersion != "" && currentVersion != "dev" {
		return nil, fmt.Errorf("invalid BeePlayer version %q", currentVersion)
	}
	if client == nil {
		client = http.DefaultClient
	}
	endpoint := gitHubAPI + "/repos/" + owner + "/" + name + "/releases"
	mark := func(release *GitHubRelease, version releaseVersion) *GitHubRelease {
		release.Version = strings.TrimPrefix(release.TagName, "v")
		release.Newer = !valid || compareReleaseVersions(version, current) > 0
		return release
	}
	var latest GitHubRelease
	found, err := getGitHubReleaseJSON(ctx, client, endpoint+"/latest", &latest)
	if err != nil {
		return nil, err
	}
	if version, ok := latest.eligible(); found && ok {
		return mark(&latest, version), nil
	}
	var newest *GitHubRelease
	var newestVersion releaseVersion
	const pageSize, maxPages = 100, 10
	for page := 1; page <= maxPages; page++ {
		var releases []GitHubRelease
		found, err := getGitHubReleaseJSON(ctx, client, fmt.Sprintf("%s?per_page=%d&page=%d", endpoint, pageSize, page), &releases)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("GitHub releases for %s were not found", repo)
		}
		for _, release := range releases {
			version, ok := release.eligible()
			if ok && (newest == nil || compareReleaseVersions(version, newestVersion) > 0) {
				newest, newestVersion = mark(&release, version), version
			}
		}
		if len(releases) < pageSize {
			break
		}
	}
	return newest, nil
}

func (r GitHubRelease) eligible() (releaseVersion, bool) {
	version, valid := parseReleaseVersion(r.TagName)
	return version, valid && !r.Draft && !r.Prerelease && len(version.prerelease) == 0
}

func getGitHubReleaseJSON(ctx context.Context, client *http.Client, address string, dst any) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "BeePlayer")
	response, err := client.Do(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotFound:
		return false, nil
	case http.StatusOK:
		decoder := json.NewDecoder(io.LimitReader(response.Body, 32<<20))
		if err := decoder.Decode(dst); err != nil {
			return false, fmt.Errorf("decode GitHub releases: %w", err)
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			return false, errors.New("invalid trailing data in GitHub releases response")
		}
		return true, nil
	default:
		return false, fmt.Errorf("GitHub releases returned HTTP %d", response.StatusCode)
	}
}

type releaseVersion struct {
	core       [3]string
	prerelease []string
}

func parseReleaseVersion(value string) (releaseVersion, bool) {
	match := semverPattern.FindStringSubmatch(strings.TrimPrefix(value, "v"))
	if match == nil {
		return releaseVersion{}, false
	}
	version := releaseVersion{core: [3]string{match[1], match[2], match[3]}}
	if match[5] != "" {
		version.prerelease = strings.Split(match[5], ".")
		for _, part := range version.prerelease {
			if len(part) > 1 && part[0] == '0' && numericIdentifier(part) {
				return releaseVersion{}, false
			}
		}
	}
	return version, true
}

func compareReleaseVersions(a, b releaseVersion) int {
	for i, part := range a.core {
		if order := compareNumericIdentifiers(part, b.core[i]); order != 0 {
			return order
		}
	}
	if len(a.prerelease) == 0 || len(b.prerelease) == 0 {
		// A final release sorts after all prereleases of the same version.
		return len(b.prerelease) - len(a.prerelease)
	}
	for i := range min(len(a.prerelease), len(b.prerelease)) {
		x, y := a.prerelease[i], b.prerelease[i]
		var order int
		switch nx, ny := numericIdentifier(x), numericIdentifier(y); {
		case nx && ny:
			order = compareNumericIdentifiers(x, y)
		case nx:
			order = -1
		case ny:
			order = 1
		default:
			order = strings.Compare(x, y)
		}
		if order != 0 {
			return order
		}
	}
	return len(a.prerelease) - len(b.prerelease)
}

func numericIdentifier(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' }) == -1
}

func compareNumericIdentifiers(a, b string) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	return strings.Compare(a, b)
}
