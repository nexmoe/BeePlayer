package streaminfo

import (
	"cmp"
	"slices"

	"github.com/nexmoe/BeePlayer/internal/model"
)

// SourceRankInput retains numeric media metadata all the way to the
// shared playback ranker, including whether a size is a range.
type SourceRankInput struct {
	Size       model.StreamSize
	Resolution string // fallback for rows without a probe
	Sample     model.StreamNetworkSample
	Pending    bool
}

func ParseResolutionHeight(raw string) int { return model.ParseResolutionHeight(raw) }

// SortBySmartScore keeps Smart first and pending/failed rows last. Completed
// rows use the same throughput, headroom and quality rules as startup.
func SortBySmartScore[T any](
	items []T,
	isSmart func(T) bool,
	inputOf func(T) SourceRankInput,
) []T {
	out := slices.Clone(items)
	if len(out) <= 1 || inputOf == nil {
		return out
	}

	// Read each reactive row once so all ranking passes use one snapshot.
	type row struct {
		index int
		group int
		rank  model.StreamRank
	}
	rows := make([]row, len(items))
	for i, item := range items {
		rows[i].index = i
		if isSmart != nil && isSmart(item) {
			continue
		}
		in := inputOf(item)
		switch {
		case in.Pending:
			rows[i].group = 2
		case in.Sample.BytesPerSecond <= 0:
			rows[i].group = 3
		default:
			if in.Size.Resolution == "" {
				in.Size.Resolution = in.Resolution
			}
			rows[i].group = 1
			rows[i].rank = in.Sample.RankWithSize(in.Size)
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int { return cmp.Compare(a.group, b.group) })
	first := 0
	for first < len(rows) && rows[first].group == 0 {
		first++
	}
	end := first
	for end < len(rows) && rows[end].group == 1 {
		end++
	}
	model.SortStreamRanks(rows[first:end], func(r row) model.StreamRank { return r.rank })
	for i, r := range rows {
		out[i] = items[r.index]
	}
	return out
}

// SortByDownloadSpeed is a convenience wrapper around SortBySmartScore when no
// resolution metadata is supplied (pure speed + TTFB descending).
func SortByDownloadSpeed[T any](
	items []T,
	isSmart func(T) bool,
	sampleOf func(T) (sample model.StreamNetworkSample, pending bool),
) []T {
	if sampleOf == nil {
		return slices.Clone(items)
	}
	return SortBySmartScore(items, isSmart, func(item T) SourceRankInput {
		sample, pending := sampleOf(item)
		return SourceRankInput{Sample: sample, Pending: pending}
	})
}
