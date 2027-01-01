// Surface: in-process Agent, subtitle source HTTP contract and offscreen libmpv.
package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/model"
	"github.com/nexmoe/BeePlayer/internal/mpv"
	"github.com/nexmoe/BeePlayer/internal/player"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
	"github.com/nexmoe/BeePlayer/internal/subtitle"
)

func TestUserFindsAndAppliesOnlineSubtitlesWithAgent(t *testing.T) {
	t.Run("story question searches without changing the player, then the user applies a reviewed candidate", func(t *testing.T) {
		// Given a playing video without subtitles and two configured subtitle sources.
		mux := http.NewServeMux()
		mux.HandleFunc("POST /sub/search", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture-subtitle-token" || r.FormValue("q") != "Lesson" {
				http.Error(w, "invalid subtitle search", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"native_name":"Lesson.zh-CN.srt","lang":{"desc":"简体中文"}}]}}`)
		})
		mux.HandleFunc("POST /sub/detail", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture-subtitle-token" || r.FormValue("id") != "42" {
				http.Error(w, "invalid subtitle selection", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"status":0,"sub":{"subs":[{"id":42,"filelist":[{"f":"Lesson.zh-CN.srt","url":"/subtitle.srt?key=private-download-token"}]}]}}`)
		})
		mux.HandleFunc("GET /subtitle.srt", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("key") != "private-download-token" {
				http.Error(w, "invalid download ticket", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, "1\n00:00:00,000 --> 00:00:02,000\n这是用来测试播放器的中文字幕。\n\n2\n00:00:02,000 --> 00:00:04,000\n我们已经找到并加载了这条字幕。\n")
		})
		mux.HandleFunc("GET /subtitles", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Api-Key") != "fixture-open-subtitle-key" || r.URL.Query().Get("query") != "Lesson" {
				http.Error(w, "invalid OpenSubtitles search", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"data":[{"attributes":{"language":"zh-cn","files":[{"file_id":62,"file_name":"Lesson.1080p.zh-CN.srt"}]}}]}`)
		})
		provider := httptest.NewServer(mux)
		defer provider.Close()
		cfg, err := config.OpenStore("")
		noError(t, err)
		noError(t, cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.AssrtID, subtitle.OpenSubID}))
		controller := subtitlePlayerFixture(t, cfg, subtitle.NewRegistry(
			subtitle.NewAssrtProvider(provider.URL, "fixture-subtitle-token", provider.Client()),
			subtitle.NewOpenSubProvider(provider.URL, "fixture-open-subtitle-key", "BeePlayer tests", provider.Client()),
		))
		media := NewPlayerMediaContext(controller, nil)
		service := agentFor(t, Config{CallPlaybackMCP: plugincmd.CallScopedPlaybackMCP})
		thread, err := service.CreateThread(t.Context(), media.MediaKey(), "Subtitle search")
		noError(t, err)

		// A plain plot question can load the skill, check text tracks and search online.
		search := []action{{"Skill", `{"name":"video-story"}`}, {"list_transcripts", `{}`},
			discoverTool("find_online_subtitles"), {"find_online_subtitles", `{"query":"Lesson","languages":["zh-CN"]}`}}
		script(t, service, search, func(step int, request string) {
			if step == 0 && !strings.Contains(request, "call Skill with name video-story") {
				t.Error("player chat did not receive the story skill routing instruction")
			}
			if step == 1 && !strings.Contains(request, "the subtitle matches shown in the chat") {
				t.Error("agent did not receive the skill's subtitle fallback instructions")
			}
		})
		run := complete(t, service, SendRequest{ThreadID: thread.ID, Text: "这段讲了什么？", MediaContext: media}, nil)
		if len(run.Tools) != len(search) {
			t.Fatalf("story question tool results: %+v", run.Tools)
		}
		for i, step := range search {
			if run.Tools[i].Name != step.name || run.Tools[i].Status != harness.ToolCompleted {
				t.Fatalf("story question tool results: %+v", run.Tools)
			}
		}

		// Then the application exposes a usable handle without downloading or changing the selected track.
		if snapshot := controller.Info.Snapshot(); snapshot.SID > 0 || len(snapshot.SubTracks) != 0 {
			t.Fatalf("find switched subtitles: id %d, tracks %+v", snapshot.SID, snapshot.SubTracks)
		}
		thread, err = service.GetThread(t.Context(), thread.ID)
		noError(t, err)
		var handle string
		for _, message := range thread.Messages {
			for _, part := range message.Parts {
				if part.ToolName != "find_online_subtitles" || part.Output == nil {
					continue
				}
				raw, err := json.Marshal(part.Output)
				noError(t, err)
				if strings.Contains(string(raw), "fixture-subtitle-token") || strings.Contains(string(raw), "fixture-open-subtitle-key") || strings.Contains(string(raw), "private-download-token") || strings.Contains(string(raw), provider.URL) {
					t.Fatal("the search exposed internal request data")
				}
				var matches struct {
					Candidates []struct {
						ID, Name, ProviderID string
					}
				}
				noError(t, json.Unmarshal(raw, &matches))
				if len(matches.Candidates) != 2 {
					t.Fatalf("unexpected candidates: %+v", matches.Candidates)
				}
				for _, candidate := range matches.Candidates {
					switch candidate.ProviderID {
					case subtitle.AssrtID:
						if candidate.Name != "Lesson.zh-CN.srt" {
							t.Fatalf("incorrect Assrt candidate: %+v", candidate)
						}
						handle = candidate.ID
					case subtitle.OpenSubID:
						if candidate.Name != "Lesson.1080p.zh-CN.srt" {
							t.Fatalf("incorrect OpenSubtitles candidate: %+v", candidate)
						}
					default:
						t.Fatalf("unexpected provider: %+v", candidate)
					}
				}
			}
		}
		if handle == "" || handle == "42" {
			t.Fatalf("expected an opaque candidate handle, got %q", handle)
		}

		// When the user declines applying the candidate, the video still has no active subtitle.
		apply := []action{discoverTool("apply_online_subtitle"), {"apply_online_subtitle", stringify(object{"candidateId": handle, "slot": "primary"})}}
		script(t, service, apply, nil)
		denied := false
		run = complete(t, service, SendRequest{ThreadID: thread.ID, Text: "Review this candidate", MediaContext: media}, func(event harness.Event) {
			if event.Approval != nil {
				denied = true
				noError(t, service.ResolveApproval(event.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalDeny}))
			}
		})
		if !denied || controller.Info.Snapshot().SID > 0 {
			t.Fatalf("the player changed subtitles without approval: %+v", run.Tools)
		}

		// When the user confirms a particular candidate, the real player mounts it.
		script(t, service, apply, nil)
		run = complete(t, service, SendRequest{ThreadID: thread.ID, Text: "Apply this candidate as the primary subtitle", MediaContext: media}, func(event harness.Event) {
			if event.Approval != nil {
				noError(t, service.ResolveApproval(event.Approval.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow}))
			}
		})
		if len(run.Tools) != 2 || run.Tools[1].Name != "apply_online_subtitle" || run.Tools[1].Status != harness.ToolCompleted {
			t.Fatalf("apply tool results: %+v", run.Tools)
		}
		if tracks := media.ListSubtitles(); len(tracks) != 1 || !tracks[0].Selected || !tracks[0].External {
			t.Fatalf("the selected candidate did not become the active subtitle: %+v", tracks)
		}

		// Turning display off still lets the Agent read the downloaded track in a follow-up.
		noError(t, controller.SetTrack(model.TrackSub, 0))
		tracks := media.ListSubtitles()
		for deadline := time.Now().Add(time.Second); len(tracks) == 1 && tracks[0].Selected && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
			tracks = media.ListSubtitles()
		}
		if len(tracks) != 1 || tracks[0].Selected {
			t.Fatalf("the downloaded track must be available with subtitles off: %+v", tracks)
		}
		read := []action{{"list_transcripts", `{}`}, {"select_transcript", stringify(object{"id": tracks[0].Key})}, {"read_transcript", `{"startSec":0,"endSec":2}`}}
		script(t, service, read, func(step int, request string) {
			if step == len(read) && (!strings.Contains(request, "这是用来测试播放器的中文字幕。") || strings.Contains(request, "我们已经找到并加载了这条字幕。")) {
				t.Error("follow-up did not receive just the requested section of the cached transcript")
			}
		})
		run = complete(t, service, SendRequest{ThreadID: thread.ID, Text: "开头两秒说了什么？", MediaContext: media}, nil)
		if len(run.Tools) != len(read) || run.Tools[len(read)-1].Status != harness.ToolCompleted || controller.Info.Snapshot().SID > 0 {
			t.Fatalf("reading the cached track failed or enabled subtitles: %+v", run.Tools)
		}

		// When the user turns off the source, the earlier selection cannot be used again.
		noError(t, cfg.Set(config.KeyOnlineSubProviders, []string{subtitle.OpenSubID}))
		script(t, service, []action{discoverTool("apply_online_subtitle"), {"apply_online_subtitle", stringify(object{"candidateId": handle, "slot": "secondary"})}}, nil)
		run = complete(t, service, SendRequest{ThreadID: thread.ID, Text: "Load the earlier match as the secondary subtitle", MediaContext: media}, nil)
		if len(run.Tools) != 2 || run.Tools[1].Name != "apply_online_subtitle" || run.Tools[1].Status != harness.ToolError || !strings.Contains(run.Tools[1].ErrorText, "expired") ||
			controller.Info.Snapshot().SecondSID > 0 {
			t.Fatalf("disabled-source result could still be applied: %+v", run.Tools)
		}
	})
}

func subtitlePlayerFixture(t *testing.T, cfg *config.Store, registry *subtitle.Registry) *player.Core {
	t.Helper()
	lib, err := mpv.LoadLibrary("../../deps/darwin-" + runtime.GOARCH + "/libmpv.2.dylib")
	if err != nil {
		t.Skipf("BeePlayer libmpv is unavailable: %v", err)
	}
	dir := t.TempDir()
	m := player.NewManager(player.ManagerDeps{Config: cfg, DataDir: dir, Subtitles: registry,
		NewMPV:                 func() *mpv.Controller { return mpv.NewNativeController(lib) },
		OnlineSubtitleCacheDir: func() string { return dir }})
	t.Cleanup(func() { m.ShutdownAll(5 * time.Second) })
	c := m.NewPlayerCoreWithOptions(map[string]string{"vo": "null", "ao": "null", "pause": "yes", "hwdec": "no"})
	changed := make(chan struct{}, 1)
	stop := c.Info.OnChange(func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	defer stop()
	if c.OpenURLs([]string{"av://lavfi:color=c=red:s=64x64:r=10"}) != 1 {
		t.Fatal("could not open fixture video")
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for {
		snapshot := c.Info.Snapshot()
		if snapshot.PlaybackGeneration > 0 && len(snapshot.VideoTracks) > 0 {
			return c
		}
		select {
		case <-changed:
		case <-deadline.C:
			t.Fatalf("fixture video did not become ready: %+v", snapshot)
		}
	}
}
