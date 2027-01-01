// Command releasechangelog generates, updates, and renders BeePlayer changelogs
// and GitHub Release notes from Conventional Commits, CHANGELOG.md, and built
// release assets.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	managedStartMarker = "<!-- beeplayer-release-notes:start -->"
	managedEndMarker   = "<!-- beeplayer-release-notes:end -->"
	commitMarkerPrefix = "<!-- beeplayer-release-commit:"
	commitMarkerSuffix = " -->"
)

var (
	semverPattern       = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
	conventionalPattern = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_-]*)(?:\(([^)]+)\))?(!)?:\s*(.+)$`)
	prNumberPattern     = regexp.MustCompile(`\(#([0-9]+)\)`)
	headingDatePattern  = regexp.MustCompile(`^##\s+\[?([^\]\s]+)\]?(?:\s*-\s*(\S+))?\s*$`)
)

type options struct {
	version           string
	tag               string
	commit            string
	prevTag           string
	repo              string
	date              string
	changelogPath     string
	versionFile       string
	bump              string
	writeVersionFile  bool
	updateChangelog   bool
	writeReleaseNotes string
	assetsDir         string
	existingBodyFile  string
	printPrevTag      bool
	printIsPrerelease bool
}

type commitEntry struct {
	SHA         string
	ShortSHA    string
	Type        string
	Scope       string
	Description string
	Breaking    bool
	PRNumbers   []string
}

type assetRow struct {
	Platform string
	Arch     string
	FileName string
	Kind     string
	Size     int64
	Order    int
}

func main() {
	opts := parseFlags()
	if err := run(opts); err != nil {
		fmt.Fprintf(os.Stderr, "releasechangelog: %v\n", err)
		os.Exit(1)
	}
}

// parseFlags parses CLI options for version bumping, changelog generation, and release notes rendering.
func parseFlags() options {
	var opts options
	flag.StringVar(&opts.version, "version", "", "SemVer release version without leading v (e.g. 2.0.0 or 2.1.0-beta.1)")
	flag.StringVar(&opts.tag, "tag", "", "Git tag name (defaults to v<version>)")
	flag.StringVar(&opts.commit, "commit", "HEAD", "Target git commit or ref")
	flag.StringVar(&opts.prevTag, "prev-tag", "", "Previous git tag override (auto-detected if omitted)")
	flag.StringVar(&opts.repo, "repo", defaultRepo(), "GitHub repository in owner/name format")
	flag.StringVar(&opts.date, "date", "", "Release date YYYY-MM-DD (defaults to target commit date)")
	flag.StringVar(&opts.changelogPath, "changelog", "CHANGELOG.md", "Path to CHANGELOG.md")
	flag.StringVar(&opts.versionFile, "version-file", "internal/buildversion/VERSION", "Path to VERSION file")
	flag.StringVar(&opts.bump, "bump", "", "Compute next version from version-file: patch, minor, or major")
	flag.BoolVar(&opts.writeVersionFile, "write-version-file", false, "Write the bumped or specified version into version-file")
	flag.BoolVar(&opts.updateChangelog, "update-changelog", false, "Insert generated version section into CHANGELOG.md when absent")
	flag.StringVar(&opts.writeReleaseNotes, "write-release-notes", "", "Write rendered GitHub Release markdown to this file")
	flag.StringVar(&opts.assetsDir, "assets-dir", "", "Directory containing release assets to list in the Downloads table")
	flag.StringVar(&opts.existingBodyFile, "existing-body-file", "", "Existing GitHub Release body file to preserve custom notes")
	flag.BoolVar(&opts.printPrevTag, "print-prev-tag", false, "Print detected previous tag and exit")
	flag.BoolVar(&opts.printIsPrerelease, "print-is-prerelease", false, "Print true/false for whether version is a prerelease and exit")
	flag.Parse()
	return opts
}

// defaultRepo returns GITHUB_REPOSITORY when present or the BeePlayer canonical repository slug.
func defaultRepo() string {
	if repo := strings.TrimSpace(os.Getenv("GITHUB_REPOSITORY")); repo != "" {
		return repo
	}
	return "nexmoe/BeePlayer"
}

// run executes the requested releasechangelog operation.
func run(opts options) error {
	if opts.bump != "" {
		current, err := readVersionFile(opts.versionFile)
		if err != nil {
			return err
		}
		next, err := bumpSemVer(current, opts.bump)
		if err != nil {
			return err
		}
		if opts.writeVersionFile {
			if err := os.WriteFile(opts.versionFile, []byte(next+"\n"), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", opts.versionFile, err)
			}
		}
		fmt.Println(next)
		return nil
	}

	version := strings.TrimPrefix(strings.TrimSpace(opts.version), "v")
	isPre, err := validateSemVer(version)
	if err != nil {
		return err
	}
	if opts.printIsPrerelease {
		fmt.Println(isPre)
		return nil
	}
	if opts.writeVersionFile {
		if err := os.WriteFile(opts.versionFile, []byte(version+"\n"), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", opts.versionFile, err)
		}
	}

	tag := strings.TrimSpace(opts.tag)
	if tag == "" {
		tag = "v" + version
	}
	commitSHA, err := gitOutput("rev-parse", "--verify", opts.commit+"^{commit}")
	if err != nil {
		return fmt.Errorf("resolve commit %q: %w", opts.commit, err)
	}
	date := strings.TrimSpace(opts.date)
	if date == "" {
		if d, err := gitOutput("show", "-s", "--format=%cs", commitSHA); err == nil && d != "" {
			date = d
		} else {
			date = time.Now().UTC().Format("2006-01-02")
		}
	}
	prevTag := strings.TrimSpace(opts.prevTag)
	if prevTag == "" {
		prevTag, err = detectPreviousTag(commitSHA, tag, isPre)
		if err != nil {
			return err
		}
	}
	if opts.printPrevTag {
		fmt.Println(prevTag)
		return nil
	}

	commits, err := loadCommits(prevTag, commitSHA)
	if err != nil {
		return err
	}

	changelogRaw := ""
	if data, err := os.ReadFile(opts.changelogPath); err == nil {
		changelogRaw = string(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", opts.changelogPath, err)
	}

	curatedSection, hasCurated := extractChangelogSection(changelogRaw, version)
	generatedSection := renderCommitsMarkdown(commits, opts.repo, false)
	releaseCommitsMarkdown := renderCommitsMarkdown(commits, opts.repo, true)

	primaryNotes := curatedSection
	usedCurated := hasCurated
	if !hasCurated {
		unreleased, hasUnreleased := extractChangelogSection(changelogRaw, "Unreleased")
		primaryNotes = combineUnreleasedAndGenerated(unreleased, generatedSection)
		if strings.TrimSpace(primaryNotes) == "" {
			primaryNotes = "### Improvements\n\n- Maintenance and packaging release."
		}
		if opts.updateChangelog {
			updated := upsertChangelogSection(changelogRaw, version, date, primaryNotes, hasUnreleased)
			if err := os.WriteFile(opts.changelogPath, []byte(updated), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", opts.changelogPath, err)
			}
		}
	}

	if opts.writeReleaseNotes != "" {
		var assets []assetRow
		if opts.assetsDir != "" {
			assets, err = scanAssets(opts.assetsDir)
			if err != nil {
				return err
			}
		}
		existingBody := ""
		if opts.existingBodyFile != "" {
			if data, err := os.ReadFile(opts.existingBodyFile); err == nil {
				existingBody = string(data)
			} else if !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("read existing body %s: %w", opts.existingBodyFile, err)
			}
		}
		notes := buildReleaseBody(releaseBodyInput{
			Version:         version,
			Tag:             tag,
			PrevTag:         prevTag,
			CommitSHA:       commitSHA,
			Repo:            opts.repo,
			PrimaryNotes:    primaryNotes,
			DetailedCommits: releaseCommitsMarkdown,
			CommitCount:     len(commits),
			UsedCurated:     usedCurated,
			Assets:          assets,
			ExistingBody:    existingBody,
		})
		if err := os.MkdirAll(filepath.Dir(opts.writeReleaseNotes), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(opts.writeReleaseNotes, []byte(notes), 0o644); err != nil {
			return fmt.Errorf("write release notes %s: %w", opts.writeReleaseNotes, err)
		}
	}

	return nil
}

// readVersionFile reads and validates the base version stored in versionFile.
func readVersionFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(data)), "v")
	if _, err := validateSemVer(v); err != nil {
		return "", fmt.Errorf("invalid version in %s: %w", path, err)
	}
	return v, nil
}

// validateSemVer validates a SemVer string without a leading v and reports whether it is a prerelease.
func validateSemVer(version string) (bool, error) {
	m := semverPattern.FindStringSubmatch(version)
	if m == nil {
		return false, fmt.Errorf("expected SemVer (MAJOR.MINOR.PATCH[-prerelease]), got %q", version)
	}
	return m[4] != "", nil
}

// bumpSemVer increments a SemVer string by patch, minor, or major.
func bumpSemVer(current, bump string) (string, error) {
	m := semverPattern.FindStringSubmatch(strings.TrimPrefix(strings.TrimSpace(current), "v"))
	if m == nil {
		return "", fmt.Errorf("invalid base SemVer %q", current)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	switch strings.ToLower(strings.TrimSpace(bump)) {
	case "patch":
		if m[4] != "" {
			return fmt.Sprintf("%d.%d.%d", major, minor, patch), nil
		}
		return fmt.Sprintf("%d.%d.%d", major, minor, patch+1), nil
	case "minor":
		return fmt.Sprintf("%d.%d.0", major, minor+1), nil
	case "major":
		return fmt.Sprintf("%d.0.0", major+1), nil
	default:
		return "", fmt.Errorf("unsupported bump %q (expected patch, minor, or major)", bump)
	}
}

// gitOutput runs a git command and returns trimmed stdout.
func gitOutput(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// detectPreviousTag finds the most recent SemVer tag reachable from commitSHA, excluding currentTag.
func detectPreviousTag(commitSHA, currentTag string, allowPrerelease bool) (string, error) {
	out, err := gitOutput("tag", "--merged", commitSHA, "--sort=-v:refname", "v*")
	if err != nil {
		return "", err
	}
	if out == "" {
		return "", nil
	}
	var fallbackPre string
	for _, line := range strings.Split(out, "\n") {
		candidate := strings.TrimSpace(line)
		if candidate == "" || candidate == currentTag {
			continue
		}
		isPre, err := validateSemVer(strings.TrimPrefix(candidate, "v"))
		if err != nil {
			continue
		}
		if isPre && !allowPrerelease {
			if fallbackPre == "" {
				fallbackPre = candidate
			}
			continue
		}
		return candidate, nil
	}
	return fallbackPre, nil
}

// loadCommits retrieves and parses non-merge commits in prevTag..commitSHA (or commitSHA when prevTag is empty).
func loadCommits(prevTag, commitSHA string) ([]commitEntry, error) {
	revRange := commitSHA
	if prevTag != "" {
		revRange = prevTag + ".." + commitSHA
	}
	raw, err := gitOutput("log", "--no-merges", "--format=%H%x1f%s%x1f%b%x1e", revRange)
	if err != nil {
		return nil, err
	}
	return parseGitLogRecords(raw), nil
}

// parseGitLogRecords parses NUL/ASCII-delimited git log output into structured commit entries.
func parseGitLogRecords(raw string) []commitEntry {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	records := strings.Split(raw, "\x1e")
	var entries []commitEntry
	for _, rec := range records {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\x1f", 3)
		if len(parts) < 2 {
			continue
		}
		sha := strings.TrimSpace(parts[0])
		subject := strings.TrimSpace(parts[1])
		body := ""
		if len(parts) == 3 {
			body = strings.TrimSpace(parts[2])
		}
		if shouldSkipCommit(subject, body) {
			continue
		}
		entries = append(entries, parseCommit(sha, subject, body))
	}
	return entries
}

// shouldSkipCommit filters out noisy release-bump and skip-changelog commits.
func shouldSkipCommit(subject, body string) bool {
	lower := strings.ToLower(strings.TrimSpace(subject))
	if lower == "" {
		return true
	}
	if strings.Contains(lower, "[skip changelog]") || strings.Contains(strings.ToLower(body), "[skip changelog]") {
		return true
	}
	if strings.HasPrefix(lower, "merge pull request") || strings.HasPrefix(lower, "merge branch") {
		return true
	}
	if strings.HasPrefix(lower, "chore(release):") || strings.HasPrefix(lower, "release:") {
		return true
	}
	return false
}

// parseCommit parses a Conventional Commit header and body into a structured commitEntry.
func parseCommit(sha, subject, body string) commitEntry {
	shortSHA := sha
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}
	entry := commitEntry{
		SHA:         sha,
		ShortSHA:    shortSHA,
		Type:        "other",
		Description: subject,
		Breaking:    strings.Contains(body, "BREAKING CHANGE:") || strings.Contains(body, "BREAKING-CHANGE:"),
	}
	if m := conventionalPattern.FindStringSubmatch(subject); m != nil {
		entry.Type = strings.ToLower(m[1])
		entry.Scope = strings.TrimSpace(m[2])
		if m[3] == "!" {
			entry.Breaking = true
		}
		entry.Description = strings.TrimSpace(m[4])
	}
	for _, match := range prNumberPattern.FindAllStringSubmatch(entry.Description, -1) {
		entry.PRNumbers = append(entry.PRNumbers, match[1])
	}
	entry.Description = strings.TrimSpace(prNumberPattern.ReplaceAllString(entry.Description, ""))
	return entry
}

// renderCommitsMarkdown formats parsed commits into Keep-a-Changelog sections.
func renderCommitsMarkdown(commits []commitEntry, repo string, withLinks bool) string {
	if len(commits) == 0 {
		return ""
	}
	buckets := map[string][]string{
		"Breaking Changes": nil,
		"Added":            nil,
		"Fixed":            nil,
		"Performance":      nil,
		"Improvements":     nil,
	}
	var lowPriority []string
	seen := map[string]bool{}

	for _, c := range commits {
		bullet := formatCommitBullet(c, repo, withLinks)
		dedupKey := strings.ToLower(c.Scope + "|" + c.Description)
		if seen[dedupKey] {
			continue
		}
		seen[dedupKey] = true

		if c.Breaking {
			buckets["Breaking Changes"] = append(buckets["Breaking Changes"], bullet)
			continue
		}
		switch c.Type {
		case "feat":
			buckets["Added"] = append(buckets["Added"], bullet)
		case "fix":
			buckets["Fixed"] = append(buckets["Fixed"], bullet)
		case "perf":
			buckets["Performance"] = append(buckets["Performance"], bullet)
		case "refactor", "style", "ui", "ux", "i18n", "a11y", "docs", "build", "packaging":
			buckets["Improvements"] = append(buckets["Improvements"], bullet)
		case "chore", "ci", "test":
			lowPriority = append(lowPriority, bullet)
		default:
			buckets["Improvements"] = append(buckets["Improvements"], bullet)
		}
	}

	totalMain := len(buckets["Breaking Changes"]) + len(buckets["Added"]) + len(buckets["Fixed"]) + len(buckets["Performance"]) + len(buckets["Improvements"])
	if totalMain == 0 && len(lowPriority) > 0 {
		buckets["Improvements"] = lowPriority
	}

	order := []string{"Breaking Changes", "Added", "Fixed", "Performance", "Improvements"}
	var sections []string
	for _, heading := range order {
		items := buckets[heading]
		if len(items) == 0 {
			continue
		}
		var b strings.Builder
		b.WriteString("### " + heading + "\n\n")
		for _, item := range items {
			b.WriteString("- " + item + "\n")
		}
		sections = append(sections, strings.TrimRight(b.String(), "\n"))
	}
	return strings.Join(sections, "\n\n")
}

// formatCommitBullet formats a single commit entry with optional scope emphasis and GitHub links.
func formatCommitBullet(c commitEntry, repo string, withLinks bool) string {
	desc := capitalizeFirst(strings.TrimSpace(c.Description))
	if !strings.HasSuffix(desc, ".") && !strings.HasSuffix(desc, "!") && !strings.HasSuffix(desc, "?") {
		desc += "."
	}
	var line strings.Builder
	if c.Scope != "" {
		line.WriteString("**" + c.Scope + "**: ")
	}
	line.WriteString(desc)
	if withLinks && repo != "" {
		var refs []string
		for _, pr := range c.PRNumbers {
			refs = append(refs, fmt.Sprintf("[#%s](https://github.com/%s/pull/%s)", pr, repo, pr))
		}
		if c.ShortSHA != "" && c.SHA != "" {
			refs = append(refs, fmt.Sprintf("[`%s`](https://github.com/%s/commit/%s)", c.ShortSHA, repo, c.SHA))
		}
		if len(refs) > 0 {
			line.WriteString(" (" + strings.Join(refs, ", ") + ")")
		}
	} else if len(c.PRNumbers) > 0 {
		var prs []string
		for _, pr := range c.PRNumbers {
			prs = append(prs, "#"+pr)
		}
		line.WriteString(" (" + strings.Join(prs, ", ") + ")")
	}
	return line.String()
}

// capitalizeFirst uppercases the first ASCII letter of s without disturbing backtick-prefixed code tokens.
func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	if s[0] >= 'a' && s[0] <= 'z' {
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// extractChangelogSection returns the body under "## [<target>]" or "## <target>" in CHANGELOG.md.
func extractChangelogSection(changelog, target string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(changelog, "\r\n", "\n"), "\n")
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(target), "v"))
	for i, line := range lines {
		m := headingDatePattern.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(m[1]), "v"))
		if name != want {
			continue
		}
		var body []string
		for _, next := range lines[i+1:] {
			if strings.HasPrefix(next, "## ") {
				break
			}
			body = append(body, next)
		}
		trimmed := strings.TrimSpace(strings.Join(body, "\n"))
		if trimmed != "" {
			return trimmed, true
		}
		return "", false
	}
	return "", false
}

// combineUnreleasedAndGenerated merges manual Unreleased notes with commit-derived notes when absent.
func combineUnreleasedAndGenerated(unreleased, generated string) string {
	u := strings.TrimSpace(unreleased)
	g := strings.TrimSpace(generated)
	switch {
	case u != "" && g != "":
		return u + "\n\n" + g
	case u != "":
		return u
	default:
		return g
	}
}

// upsertChangelogSection inserts "## [version] - date" at the top of CHANGELOG.md and clears promoted Unreleased notes.
func upsertChangelogSection(changelog, version, date, body string, clearUnreleased bool) string {
	normalized := strings.ReplaceAll(changelog, "\r\n", "\n")
	if strings.TrimSpace(normalized) == "" {
		return fmt.Sprintf("# Changelog\n\n## [%s] - %s\n\n%s\n", version, date, strings.TrimSpace(body))
	}
	lines := strings.Split(normalized, "\n")
	var out []string
	inserted := false
	newBlock := fmt.Sprintf("## [%s] - %s\n\n%s", version, date, strings.TrimSpace(body))

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		m := headingDatePattern.FindStringSubmatch(strings.TrimSpace(line))
		if m != nil && strings.EqualFold(strings.TrimSpace(m[1]), "Unreleased") {
			out = append(out, line)
			if clearUnreleased {
				// Skip existing Unreleased body lines until the next ## heading.
				for i+1 < len(lines) && !strings.HasPrefix(lines[i+1], "## ") {
					i++
				}
				out = append(out, "")
				out = append(out, newBlock)
				out = append(out, "")
				inserted = true
			}
			continue
		}
		if !inserted && strings.HasPrefix(line, "## ") {
			if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "")
			}
			out = append(out, newBlock)
			out = append(out, "")
			inserted = true
		}
		out = append(out, line)
	}
	if !inserted {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, newBlock)
	}
	result := strings.TrimRight(strings.Join(out, "\n"), "\n") + "\n"
	return result
}

type releaseBodyInput struct {
	Version         string
	Tag             string
	PrevTag         string
	CommitSHA       string
	Repo            string
	PrimaryNotes    string
	DetailedCommits string
	CommitCount     int
	UsedCurated     bool
	Assets          []assetRow
	ExistingBody    string
}

// buildReleaseBody renders the GitHub Release markdown body, preserving any custom user notes outside the managed markers.
func buildReleaseBody(in releaseBodyInput) string {
	var managed strings.Builder
	managed.WriteString(managedStartMarker + "\n")
	if in.CommitSHA != "" {
		managed.WriteString(commitMarkerPrefix + in.CommitSHA + commitMarkerSuffix + "\n")
	}
	managed.WriteString("\n")
	managed.WriteString(strings.TrimSpace(in.PrimaryNotes))
	managed.WriteString("\n")

	if in.UsedCurated && strings.TrimSpace(in.DetailedCommits) != "" && in.CommitCount > 0 {
		managed.WriteString("\n<details>\n")
		if in.PrevTag != "" {
			managed.WriteString(fmt.Sprintf("<summary>Detailed changes since %s (%d commits)</summary>\n\n", in.PrevTag, in.CommitCount))
		} else {
			managed.WriteString(fmt.Sprintf("<summary>Detailed changes (%d commits)</summary>\n\n", in.CommitCount))
		}
		managed.WriteString(strings.TrimSpace(in.DetailedCommits) + "\n\n")
		managed.WriteString("</details>\n")
	}

	if len(in.Assets) > 0 {
		managed.WriteString("\n### Downloads\n\n")
		managed.WriteString("| Platform | Architecture | Package | Size |\n")
		managed.WriteString("| --- | --- | --- | ---: |\n")
		var sources []assetRow
		for _, a := range in.Assets {
			if a.Kind == "source" || a.Kind == "checksum" || a.Kind == "updater" {
				if a.Kind == "source" {
					sources = append(sources, a)
				}
				continue
			}
			link := fmt.Sprintf("[`%s`](https://github.com/%s/releases/download/%s/%s)", a.FileName, in.Repo, in.Tag, a.FileName)
			managed.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", a.Platform, a.Arch, link, formatBytes(a.Size)))
		}
		if len(sources) > 0 {
			managed.WriteString("\n<details>\n<summary>LGPL corresponding media source archives</summary>\n\n")
			for _, s := range sources {
				link := fmt.Sprintf("[`%s`](https://github.com/%s/releases/download/%s/%s)", s.FileName, in.Repo, in.Tag, s.FileName)
				managed.WriteString(fmt.Sprintf("- %s (%s)\n", link, formatBytes(s.Size)))
			}
			managed.WriteString("\n</details>\n")
		}
		managed.WriteString("\n### Verification\n\n")
		managed.WriteString("Verify any downloaded file against `SHA256SUMS.txt`:\n\n")
		managed.WriteString("```sh\nshasum -a 256 -c SHA256SUMS.txt --ignore-missing\n```\n")
	}

	if in.PrevTag != "" && in.Repo != "" {
		managed.WriteString(fmt.Sprintf("\n**Full Changelog**: https://github.com/%s/compare/%s...%s\n", in.Repo, in.PrevTag, in.Tag))
	}
	managed.WriteString("\n" + managedEndMarker + "\n")

	managedText := managed.String()
	existing := strings.ReplaceAll(strings.TrimSpace(in.ExistingBody), "\r\n", "\n")
	if existing == "" {
		return managedText
	}
	startIdx := strings.Index(existing, managedStartMarker)
	endIdx := strings.Index(existing, managedEndMarker)
	if startIdx >= 0 && endIdx > startIdx {
		before := strings.TrimSpace(existing[:startIdx])
		after := strings.TrimSpace(existing[endIdx+len(managedEndMarker):])
		var parts []string
		if before != "" {
			parts = append(parts, before)
		}
		parts = append(parts, strings.TrimSpace(managedText))
		if after != "" {
			parts = append(parts, after)
		}
		return strings.Join(parts, "\n\n") + "\n"
	}
	// If the existing body looks like GitHub's auto-generated "What's Changed" boilerplate, replace it cleanly.
	if strings.HasPrefix(existing, "## What's Changed") {
		return managedText
	}
	return existing + "\n\n---\n\n" + managedText
}

// scanAssets lists and classifies built release artifacts inside dir for the Downloads table.
func scanAssets(dir string) ([]assetRow, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read assets dir %s: %w", dir, err)
	}
	var rows []assetRow
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		rows = append(rows, classifyAsset(entry.Name(), info.Size()))
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Order != rows[j].Order {
			return rows[i].Order < rows[j].Order
		}
		return rows[i].FileName < rows[j].FileName
	})
	return rows, nil
}

// classifyAsset maps a release filename to its platform, architecture, kind, and display order.
func classifyAsset(name string, size int64) assetRow {
	lower := strings.ToLower(name)
	row := assetRow{FileName: name, Size: size, Kind: "package", Order: 90}
	switch {
	case name == "SHA256SUMS.txt":
		row.Kind = "checksum"
		row.Order = 99
	case strings.HasSuffix(lower, "-media-sources.tar.gz"):
		row.Kind = "source"
		row.Order = 95
	case strings.HasPrefix(lower, "update-") && strings.HasSuffix(lower, ".json"),
		strings.HasSuffix(lower, ".delta"),
		strings.Contains(lower, "-darwin-") && strings.HasSuffix(lower, ".tar.gz"),
		strings.Contains(lower, "-windows-") && strings.HasSuffix(lower, ".tar.gz"):
		row.Kind = "updater"
		row.Order = 98
	case strings.HasSuffix(lower, ".dmg") && strings.Contains(lower, "arm64"):
		row.Platform, row.Arch, row.Order = "macOS (DMG)", "Apple Silicon (`arm64`)", 10
	case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "macos-arm64"):
		row.Platform, row.Arch, row.Order = "macOS (App Archive)", "Apple Silicon (`arm64`)", 11
	case strings.HasSuffix(lower, ".dmg") && strings.Contains(lower, "amd64"):
		row.Platform, row.Arch, row.Order = "macOS (DMG)", "Intel (`x86_64`)", 12
	case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "macos-amd64"):
		row.Platform, row.Arch, row.Order = "macOS (App Archive)", "Intel (`x86_64`)", 13
	case strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "amd64"):
		row.Platform, row.Arch, row.Order = "Windows (Installer)", "x64 (`amd64`)", 20
	case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "windows-amd64"):
		row.Platform, row.Arch, row.Order = "Windows (Portable)", "x64 (`amd64`)", 21
	case strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "arm64"):
		row.Platform, row.Arch, row.Order = "Windows (Installer)", "ARM64 (`arm64`)", 22
	case strings.HasSuffix(lower, ".zip") && strings.Contains(lower, "windows-arm64"):
		row.Platform, row.Arch, row.Order = "Windows (Portable)", "ARM64 (`arm64`)", 23
	case lower == "install.ps1":
		row.Platform, row.Arch, row.Order = "Windows (PowerShell Script)", "x64 / ARM64", 24
	case strings.HasSuffix(lower, ".appimage") && (strings.Contains(lower, "x86_64") || strings.Contains(lower, "amd64")):
		row.Platform, row.Arch, row.Order = "Linux (AppImage)", "x64 (`x86_64`)", 30
	case strings.HasSuffix(lower, ".deb") && strings.Contains(lower, "amd64"):
		row.Platform, row.Arch, row.Order = "Linux (Debian / Ubuntu)", "x64 (`amd64`)", 31
	case strings.HasSuffix(lower, ".rpm") && (strings.Contains(lower, "x86_64") || strings.Contains(lower, "amd64")):
		row.Platform, row.Arch, row.Order = "Linux (Fedora / RHEL)", "x64 (`x86_64`)", 32
	case strings.HasSuffix(lower, ".tar.gz") && strings.Contains(lower, "linux-amd64"):
		row.Platform, row.Arch, row.Order = "Linux (Tarball)", "x64 (`amd64`)", 33
	case strings.HasSuffix(lower, ".appimage") && (strings.Contains(lower, "arm64") || strings.Contains(lower, "aarch64")):
		row.Platform, row.Arch, row.Order = "Linux (AppImage)", "ARM64 (`arm64`)", 34
	case strings.HasSuffix(lower, ".deb") && strings.Contains(lower, "arm64"):
		row.Platform, row.Arch, row.Order = "Linux (Debian / Ubuntu)", "ARM64 (`arm64`)", 35
	case strings.HasSuffix(lower, ".rpm") && (strings.Contains(lower, "aarch64") || strings.Contains(lower, "arm64")):
		row.Platform, row.Arch, row.Order = "Linux (Fedora / RHEL)", "ARM64 (`aarch64`)", 36
	case strings.HasSuffix(lower, ".tar.gz") && strings.Contains(lower, "linux-arm64"):
		row.Platform, row.Arch, row.Order = "Linux (Tarball)", "ARM64 (`arm64`)", 37
	case lower == "install.sh":
		row.Platform, row.Arch, row.Order = "Linux (Install Script)", "x64 / ARM64", 38
	case strings.HasSuffix(lower, ".apk"):
		row.Platform, row.Arch, row.Order = "Android / Android TV (APK)", "ARM64 (`arm64-v8a`)", 40
	case strings.HasSuffix(lower, ".aab"):
		row.Platform, row.Arch, row.Order = "Android / Android TV (AAB)", "ARM64 (`arm64-v8a`)", 41
	default:
		row.Platform, row.Arch, row.Order = "Other", "-", 80
	}
	return row
}

// formatBytes renders a byte count as a compact human-readable string.
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(n)/float64(div), units[exp])
}

// Ensure slices import stays used for future sorting/filtering utilities if needed.
var _ = slices.Contains[[]string, string]
