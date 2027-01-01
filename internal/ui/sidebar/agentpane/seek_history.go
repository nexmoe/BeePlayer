package agentpane

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/player"
)

// Some player conversations were created before the sidebar's media key
// caught up. Verify the saved origin against the last built-in player listing
// in the selected branch before allowing a timestamp to control playback.
func legacyReplyPlaybackKey(thread harness.Thread, snapshot player.Snapshot) string {
	title := ContextText(snapshot.DisplayTitle(true), 120)
	if snapshot.CurrentURL == "" || title == "" || title != thread.Origin.Title ||
		snapshot.Duration <= 0 || math.IsNaN(snapshot.Duration) || math.IsInf(snapshot.Duration, 0) {
		return ""
	}
	for _, msg := range slices.Backward(harness.SelectedBranchMessages(&thread)) {
		for _, part := range slices.Backward(msg.Parts) {
			if part.Type != harness.PartToolResult || part.IsError ||
				part.MCPServer != harness.BeePlayerMCPServerID || part.MCPTool != "player_list" {
				continue
			}
			var listing struct {
				StructuredContent struct {
					Players []struct {
						Title    string
						Duration float64
					}
				}
			}
			raw, err := json.Marshal(part.Output)
			if err != nil || json.Unmarshal(raw, &listing) != nil {
				return ""
			}
			matches := 0
			for _, row := range listing.StructuredContent.Players {
				if ContextText(row.Title, 120) == title && row.Duration > 0 && math.Abs(row.Duration-snapshot.Duration) <= 1 {
					matches++
				}
			}
			if matches == 1 {
				return agent.MediaKeyForSnapshot(snapshot)
			}
			return ""
		}
	}
	return ""
}
