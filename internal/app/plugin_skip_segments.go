package app

import (
	"io/fs"

	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

// player.control("setSkipSegments", {generation, segments}) is available
// when snapshot.skipSegments is true. The host owns skip mode and dismissal.
func setPluginSkipSegments(core *player.Core, value any) (plugin.HostResult, error) {
	var req struct {
		Generation uint64
		Segments   []model.MediaSegment
	}
	if err := decode(value, &req); err != nil || len(req.Segments) == 0 || len(req.Segments) > 2 {
		return result(nil, fs.ErrInvalid)
	}
	for _, seg := range req.Segments {
		if (seg.Kind != model.SegmentIntro && seg.Kind != model.SegmentOutro) || seg.Start < 0 || seg.End <= seg.Start || seg.End-seg.Start > 600 {
			return result(nil, fs.ErrInvalid)
		}
	}
	return plugin.HostResult{Release: core.OfferSkipSegments(req.Generation, req.Segments)}, nil
}
