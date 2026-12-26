# HDR underlay checks

1. Compare the same paused frame in SDR and HDR with the plugin disabled, then enabled. Record OS, display, renderer, window size, scale and whether native underlay is active.
2. An OS capture can miss the separate video plane. Compare the visible display before treating a black capture as a compositing failure.
3. Remove WebView backgrounds and full-window blur one layer at a time. Keep backdrop effects inside controls. For dense animation move the workload to native stage comments, segments or HUD.
4. Restrict pointer interception with setHitRegions. Verify double-click, dragging, fullscreen, subtitles, OSC and skip controls over a bright frame.
5. Repeat after seeking, pausing and changing playback rate. Record the trace, screenshot and visible symptom separately. If controls become unreachable, disable the plugin from Settings or launch with --safe-mode.
