// Adapted from github.com/yetone/alma/server-go/internal/acphost, acpsession, agents and providers.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package acpcli

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

// acp-extension-claude 0.54.3 bundles claude-agent-sdk 0.3.197.
const ClaudeAdapterFloor = "2.1.197"

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)(-[0-9A-Za-z.-]+)?`)

func CompareClaudeVersions(a, b string) int {
	va, vb := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if va == nil || vb == nil {
		return cmp.Compare(len(va), len(vb))
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.ParseUint(va[i], 10, 64)
		y, _ := strconv.ParseUint(vb[i], 10, 64)
		if c := cmp.Compare(x, y); c != 0 {
			return c
		}
	}
	if va[4] == "" || vb[4] == "" {
		return cmp.Compare(vb[4], va[4])
	}
	left, right := strings.Split(va[4][1:], "."), strings.Split(vb[4][1:], ".")
	for i := range min(len(left), len(right)) {
		if left[i] == right[i] {
			continue
		}
		x, xe := strconv.ParseUint(left[i], 10, 64)
		y, ye := strconv.ParseUint(right[i], 10, 64)
		switch {
		case xe == nil && ye == nil:
			return cmp.Compare(x, y)
		case xe == nil:
			return -1
		case ye == nil:
			return 1
		default:
			return cmp.Compare(left[i], right[i])
		}
	}
	return cmp.Compare(len(left), len(right))
}

func adapterFloor(bin, cache string) string {
	var dirs []string
	if cache != "" {
		root := filepath.Join(cache, "_npx")
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(root, e.Name(), "node_modules", "acp-extension-claude"), filepath.Join(root, e.Name()))
			}
		}
	} else {
		if target, e := filepath.EvalSymlinks(bin); e == nil {
			bin = target
		}
		for dir, n := filepath.Dir(bin), 0; n < 7 && dir != filepath.Dir(dir); dir, n = filepath.Dir(dir), n+1 {
			dirs = append(dirs, dir)
		}
	}
	best := ""
	for _, dir := range dirs {
		b, e := os.ReadFile(filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-agent-sdk", "package.json"))
		var p struct{ ClaudeCodeVersion string }
		if e == nil && json.Unmarshal(b, &p) == nil && CompareClaudeVersions(p.ClaudeCodeVersion, best) > 0 {
			best = p.ClaudeCodeVersion
		}
	}
	if best != "" {
		return best
	}
	return ClaudeAdapterFloor
}

func (h Host) claudeExecutable(ctx context.Context, adapter, cache string) string {
	if override := h.Getenv("CLAUDE_CODE_EXECUTABLE"); override != "" {
		return override
	}
	bin := h.find("claude")
	if bin == "" {
		return ""
	}
	if real, e := filepath.EvalSymlinks(bin); e == nil && strings.Contains(filepath.ToSlash(real), "@anthropic-ai/claude-agent-sdk") {
		return ""
	}
	v, e := h.probe(ctx, bin, "--version")
	if e != nil || CompareClaudeVersions(v, adapterFloor(adapter, cache)) <= 0 {
		return ""
	}
	if strings.EqualFold(filepath.Ext(bin), ".cmd") {
		exe, args, err := mcp.Spawnable(bin, nil, h.environment(nil))
		if err != nil {
			return ""
		}
		if len(args) > 0 {
			return args[0]
		}
		return exe
	}
	return bin
}
