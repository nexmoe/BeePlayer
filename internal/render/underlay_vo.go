package render

import (
	"fmt"

	"github.com/nexmoe/BeePlayer/internal/mpv"
)

type videoOutputOption struct{ name, value string }

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}

// switchVideoOutput runs on a control goroutine. Unselecting video tears down
// the previous VO and forces mpv to read the new options when it is reselected.
func switchVideoOutput(ctrl *mpv.Controller, options []videoOutputOption) (func(), error) {
	previous := make([]string, len(options))
	for i, option := range options {
		value, err := ctrl.GetString("options/" + option.name)
		if err != nil {
			return nil, err
		}
		previous[i] = value
	}
	vid, err := ctrl.GetString("vid")
	if err != nil || vid == "no" || vid == "" {
		return nil, fmt.Errorf("%w: no selected video track", ErrUnderlayUnavailable)
	}
	if err := ctrl.SetString("vid", "no"); err != nil {
		return nil, err
	}
	restore := func(n int, track string) {
		for i := n - 1; i >= 0; i-- {
			_ = ctrl.SetString("options/"+options[i].name, previous[i])
		}
		if track != "" {
			_ = ctrl.SetString("vid", track)
		}
	}
	for i, option := range options {
		if err := ctrl.SetString("options/"+option.name, option.value); err != nil {
			restore(i, vid)
			return nil, err
		}
	}
	if err := ctrl.SetString("vid", vid); err != nil {
		restore(len(options), vid)
		return nil, err
	}
	return func() {
		current, _ := ctrl.GetString("vid")
		if current != "" && current != "no" {
			_ = ctrl.SetString("vid", "no")
		}
		restore(len(options), current)
	}, nil
}
