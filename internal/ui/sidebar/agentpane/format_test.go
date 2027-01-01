package agentpane

import "testing"

func TestComposerSkillToken(t *testing.T) {
	t.Run("user can remove the whole overview badge with one backspace", func(t *testing.T) {
		// Given a skill at the end of a draft.
		draft := "hello $overview"
		// When the editor builds the selectable text ranges.
		ranges, runs := computeComposerTextRanges(draft)
		// Then the badge occupies one atomic range covering the entire skill.
		if len(ranges) != 1 || len(runs) != 1 || runs[0].start != 6 || runs[0].end != 15 {
			t.Fatalf("unexpected pill ranges: %+v runs=%+v", ranges, runs)
		}
	})
}
