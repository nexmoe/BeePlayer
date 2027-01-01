package settings

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/config"
	"github.com/nexmoe/BeePlayer/internal/i18n"
	"github.com/nexmoe/BeePlayer/internal/syncv2"
	"github.com/nexmoe/BeePlayer/internal/ui/studio"
)

// SyncPageState binds Sync v2 live status, synced devices, and local encrypted
// .beebackup export/import to the Cloud Sync section in General settings.
type SyncPageState struct {
	w *SettingsWindow

	mu    sync.Mutex
	ctrl  SyncV2Controller
	unsub func()

	hasController  *ui.Signal[bool]
	status         *ui.Signal[syncv2.StatusSnapshot]
	manualSyncing  *ui.Signal[bool]
	actionFeedback *ui.Signal[string]
	actionIsErr    *ui.Signal[bool]
	removingDevice *ui.Signal[string]

	// Local encrypted .beebackup inline panel state
	backupPanelMode *ui.Signal[string] // "", "export", "import"
	backupPath      *ui.Signal[string]
	backupPassword  *ui.Signal[string]
	backupBusy      *ui.Signal[bool]
	backupMsg       *ui.Signal[string]
	backupIsErr     *ui.Signal[bool]
}

func newSyncPageState(w *SettingsWindow) *SyncPageState {
	ss := &SyncPageState{
		w:               w,
		hasController:   ui.NewSignal(false),
		status:          ui.NewSignalFunc(syncv2.StatusSnapshot{}, nil),
		manualSyncing:   ui.NewSignal(false),
		actionFeedback:  ui.NewSignal(""),
		actionIsErr:     ui.NewSignal(false),
		removingDevice:  ui.NewSignal(""),
		backupPanelMode: ui.NewSignal(""),
		backupPath:      ui.NewSignal(""),
		backupPassword:  ui.NewSignal(""),
		backupBusy:      ui.NewSignal(false),
		backupMsg:       ui.NewSignal(""),
		backupIsErr:     ui.NewSignal(false),
	}
	if w != nil && w.deps.SyncV2 != nil {
		ss.AttachController(w.deps.SyncV2)
	} else {
		ss.refreshDerivedStatus()
	}
	return ss
}

func (ss *SyncPageState) effectiveGOOS() string {
	if ss != nil && ss.w != nil && ss.w.goos != "" {
		return ss.w.goos
	}
	return runtime.GOOS
}

func (ss *SyncPageState) isApplePlatform() bool {
	switch ss.effectiveGOOS() {
	case "darwin", "ios":
		return true
	default:
		return false
	}
}

func (ss *SyncPageState) controller() SyncV2Controller {
	if ss == nil {
		return nil
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.ctrl
}

func (ss *SyncPageState) deriveDefaultStatus() syncv2.StatusSnapshot {
	isApple := ss.isApplePlatform()
	enabled := false
	if ss != nil && ss.w != nil && ss.w.deps.Config != nil {
		enabled = ss.w.deps.Config.Bool(config.KeyCloudSyncEnabled)
	}
	snap := syncv2.StatusSnapshot{
		Channel:         "off",
		ICloudAvailable: isApple,
	}
	if !isApple {
		snap.ICloudReason = i18n.T("settings.sync.icloudAppleOnly")
		if enabled {
			snap.Channel = "unavailable"
		}
		return snap
	}
	if enabled {
		snap.Channel = "icloud"
	}
	return snap
}

func (ss *SyncPageState) refreshDerivedStatus() {
	if ss == nil {
		return
	}
	ss.hasController.Set(false)
	ss.status.Set(ss.deriveDefaultStatus())
}

// AttachController binds a SyncV2Controller to live page state and subscribes
// to StatusSnapshot updates safely on the UI thread.
func (ss *SyncPageState) AttachController(ctrl SyncV2Controller) {
	if ss == nil {
		return
	}
	ss.mu.Lock()
	prevUnsub := ss.unsub
	ss.unsub = nil
	ss.ctrl = ctrl
	ss.mu.Unlock()

	if prevUnsub != nil {
		prevUnsub()
	}

	if ctrl == nil {
		ss.refreshDerivedStatus()
		return
	}

	snap := ctrl.Status()
	ss.hasController.Set(true)
	ss.status.Set(snap)

	unsub := ctrl.SubscribeStatus(func(next syncv2.StatusSnapshot) {
		if ss.controller() != ctrl {
			return
		}
		ss.w.postMain(func() {
			if ss.controller() != ctrl {
				return
			}
			ss.status.Set(next)
		})
	})

	ss.mu.Lock()
	if ss.ctrl == ctrl {
		ss.unsub = unsub
	} else if unsub != nil {
		unsub()
	}
	ss.mu.Unlock()
}

// RefreshSyncSources refreshes live Sync v2 status safely (kept for compatibility
// with RefreshMediaViews and page-entry call sites).
func (ss *SyncPageState) RefreshSyncSources() {
	if ss == nil {
		return
	}
	ctrl := ss.controller()
	if ctrl == nil {
		ss.refreshDerivedStatus()
		return
	}
	ss.hasController.Set(true)
	ss.status.Set(ctrl.Status())
}

// Status returns the current Sync v2 status snapshot.
func (ss *SyncPageState) Status() syncv2.StatusSnapshot {
	if ss == nil {
		return syncv2.StatusSnapshot{}
	}
	return ss.status.Peek()
}

func (ss *SyncPageState) reloadConfigAsync() {
	ctrl := ss.controller()
	if ctrl == nil {
		ss.refreshDerivedStatus()
		return
	}
	run := func() {
		_ = ctrl.ReloadConfig(context.Background())
		snap := ctrl.Status()
		ss.w.postMain(func() {
			if ss.controller() != ctrl {
				return
			}
			ss.status.Set(snap)
		})
	}
	if !mygo.App.IsReady() {
		run()
		return
	}
	go run()
}

// SyncNow triggers a manual Sync v2 cycle and updates inline feedback.
func (ss *SyncPageState) SyncNow(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctrl := ss.controller()
	if ctrl == nil {
		err := errors.New(i18n.T("settings.sync.serviceUnavailable"))
		ss.actionIsErr.Set(true)
		ss.actionFeedback.Set(err.Error())
		return err
	}
	err := ctrl.SyncNow(ctx)
	snap := ctrl.Status()
	ss.w.postMain(func() {
		ss.status.Set(snap)
		if err != nil {
			msg := i18n.Tf("settings.network.cloudSyncFailed", map[string]any{"err": err.Error()})
			ss.actionIsErr.Set(true)
			ss.actionFeedback.Set(msg)
			ss.w.toastError(msg)
		} else {
			ss.actionIsErr.Set(false)
			ss.actionFeedback.Set("")
		}
	})
	return err
}

// RemoveDevice unregisters a synced device from the remote vault.
func (ss *SyncPageState) RemoveDevice(ctx context.Context, dev syncv2.DeviceInfo) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctrl := ss.controller()
	if ctrl == nil {
		err := errors.New(i18n.T("settings.sync.serviceUnavailable"))
		ss.actionIsErr.Set(true)
		ss.actionFeedback.Set(err.Error())
		return err
	}
	err := ctrl.RemoveDevice(ctx, dev.DeviceID)
	snap := ctrl.Status()
	ss.w.postMain(func() {
		ss.status.Set(snap)
		ss.removingDevice.Set("")
		if err != nil {
			msg := i18n.Tf("settings.sync.deviceRemoveFailed", map[string]any{"err": err.Error()})
			ss.actionIsErr.Set(true)
			ss.actionFeedback.Set(msg)
			ss.w.toastError(msg)
		} else {
			name := strings.TrimSpace(dev.Name)
			if name == "" {
				name = dev.DeviceID
			}
			msg := i18n.Tf("settings.sync.deviceRemovedMsg", map[string]any{"name": name})
			ss.actionIsErr.Set(false)
			ss.actionFeedback.Set("")
			ss.w.toastSuccess(msg)
		}
	})
	return err
}

// ExportBackup exports an encrypted .beebackup archive to path protected by password.
func (ss *SyncPageState) ExportBackup(ctx context.Context, path, password string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctrl := ss.controller()
	if ctrl == nil {
		err := errors.New(i18n.T("settings.sync.serviceUnavailable"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		err := errors.New(i18n.T("settings.sync.backupPathRequired"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	if strings.TrimSpace(password) == "" {
		err := errors.New(i18n.T("settings.sync.backupKeyRequired"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	km := syncv2.BackupKeyMaterial{Passphrase: password}
	if err := ctrl.ExportBackupToPath(ctx, cleanPath, km); err != nil {
		msg := i18n.Tf("settings.sync.backupExportFailed", map[string]any{"err": err.Error()})
		ss.w.postMain(func() {
			ss.backupIsErr.Set(true)
			ss.backupMsg.Set(msg)
			ss.w.toastError(msg)
		})
		return err
	}
	msg := i18n.Tf("settings.sync.backupExportDone", map[string]any{"path": cleanPath})
	ss.w.postMain(func() {
		ss.backupIsErr.Set(false)
		ss.backupMsg.Set(msg)
		ss.backupPassword.Set("")
		ss.backupPanelMode.Set("")
		ss.w.toastSuccess(msg)
	})
	return nil
}

// ImportBackup imports an encrypted .beebackup archive from path protected by password.
func (ss *SyncPageState) ImportBackup(ctx context.Context, path, password string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctrl := ss.controller()
	if ctrl == nil {
		err := errors.New(i18n.T("settings.sync.serviceUnavailable"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		err := errors.New(i18n.T("settings.sync.backupPathRequired"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	if strings.TrimSpace(password) == "" {
		err := errors.New(i18n.T("settings.sync.backupKeyRequired"))
		ss.backupIsErr.Set(true)
		ss.backupMsg.Set(err.Error())
		return err
	}
	km := syncv2.BackupKeyMaterial{Passphrase: password}
	if err := ctrl.ImportBackupFromPath(ctx, cleanPath, km); err != nil {
		msg := i18n.Tf("settings.sync.backupImportFailed", map[string]any{"err": err.Error()})
		ss.w.postMain(func() {
			ss.backupIsErr.Set(true)
			ss.backupMsg.Set(msg)
			ss.w.toastError(msg)
		})
		return err
	}
	snap := ctrl.Status()
	msg := i18n.Tf("settings.sync.backupImportDone", map[string]any{"path": cleanPath})
	ss.w.postMain(func() {
		ss.status.Set(snap)
		ss.backupIsErr.Set(false)
		ss.backupMsg.Set(msg)
		ss.backupPassword.Set("")
		ss.backupPanelMode.Set("")
		ss.w.RefreshMediaViews()
		ss.w.toastSuccess(msg)
	})
	return nil
}

func (w *SettingsWindow) buildSyncSections() []*Section {
	return []*Section{
		{
			ID:    sectionID(PageGeneral, "Cloud Sync"),
			Title: i18n.T("settings.sync.title"),
			Items: []*Item{
				// iCloud Cloud Sync switch + clean text status
				w.icloudAutoSyncRow(),

				// Local Encrypted Backup (.beebackup) -> opens Dialog / Drawer
				ModalEditRow(ModalEditRowOptions{
					Title:          i18n.T("settings.sync.backupTitle"),
					Icon:           "export",
					DialogSubtitle: i18n.T("settings.sync.backupDesc"),
					DialogWidth:    480,
					Keywords:       []string{"sync", "backup", "beebackup", "export", "import", "offline", "archive", "migration"},
					RenderBody: func(rc *renderCtx, _ func()) {
						w.renderSyncBackupBlock(rc)
					},
				}),
			},
		},
		{
			ID:    sectionID(PageGeneral, "Synced Devices"),
			Title: i18n.T("settings.sync.devicesTitle"),
			Items: []*Item{
				{
					Title:    i18n.T("settings.sync.devicesTitle"),
					Keywords: []string{"sync", "devices", "current device", "this device", "macos", "ios", "tvos", "remove"},
					Render: func(rc *renderCtx) {
						w.renderSyncDevicesCardRows(rc)
					},
				},
			},
		},
	}
}

// Availability starts out false until the first CloudKit request completes.
func waitingForICloud(st syncv2.StatusSnapshot) bool {
	return st.Channel == "icloud" && !st.ICloudAvailable && st.ICloudReason == "" && st.LastError == ""
}

func (w *SettingsWindow) icloudAutoSyncRow() *Item {
	cfg := w.deps.Config
	ss := w.syncState
	title := i18n.T("settings.sync.icloudEnable")
	desc := i18n.T("settings.sync.icloudEnableDesc")

	it := &Item{
		Title:       title,
		Description: desc,
		Icon:        "sync",
		Keywords:    []string{"cloud sync", "sync", "icloud", "auto sync", "automatic", "e2ee", "encryption", "keychain", "macos", "ios", "tvos", "status", "sync now"},
		PrefKey:     config.KeyCloudSyncEnabled,
	}
	it.Render = func(rc *renderCtx) {
		sig := bindPref(cfg, config.KeyCloudSyncEnabled,
			func() bool { return cfg.Bool(config.KeyCloudSyncEnabled) },
			func(v bool) {
				_ = cfg.Set(config.KeyCloudSyncEnabled, v)
				ss.reloadConfigAsync()
			},
		)

		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			statusLine := func() string {
				st := ss.status.Get()
				enabled := sig.Get()
				if enabled && waitingForICloud(st) {
					return i18n.T("settings.sync.statusSyncing")
				}
				if !st.ICloudAvailable {
					if reason := strings.TrimSpace(st.ICloudReason); reason != "" {
						return reason
					}
					if !ss.isApplePlatform() {
						return i18n.T("settings.sync.icloudAppleOnly")
					}
					if !enabled {
						return ""
					}
					return i18n.T("settings.sync.statusUnavailable")
				}
				if !enabled && st.Channel != "icloud" {
					return ""
				}
				parts := []string{
					i18n.T("settings.sync.channelICloud"),
					i18n.T("settings.sync.e2eeAlwaysOnBadge"),
				}
				if st.Syncing || ss.manualSyncing.Get() {
					parts = append(parts, i18n.T("settings.sync.statusSyncing"))
				} else if st.LastSyncedAt > 0 {
					ts := time.UnixMilli(st.LastSyncedAt).Local().Format("15:04:05")
					parts = append(parts, i18n.Tf("settings.sync.statusLastSynced", map[string]any{"time": ts}))
				} else {
					parts = append(parts, i18n.T("settings.sync.statusReady"))
				}
				if st.PendingCount > 0 {
					parts = append(parts, i18n.Tf("settings.sync.pendingBadge", map[string]any{"count": st.PendingCount}))
				}
				if st.ClockDriftWarn {
					parts = append(parts, i18n.T("settings.sync.clockDriftBadge"))
				}
				return strings.Join(parts, " · ")
			}

			errText := func() string {
				if e := strings.TrimSpace(ss.status.Get().LastError); e != "" {
					return e
				}
				if ss.actionIsErr.Get() {
					return strings.TrimSpace(ss.actionFeedback.Get())
				}
				return ""
			}

			renderRowShellCore(rc, it.Icon, title, statusLine, config.KeyCloudSyncEnabled, false, func() {
				sw := settingsSwitch(rc, sig, "").Label(title)
				if rc.disabled != nil {
					sw.Disabled(rc.disabled)
				}
			})

			ui.Show(func() bool { return errText() != "" }, func() {
				leftPad := rc.nestedLeftInset()
				if rc.isCompact() {
					leftPad = rc.cardPadX()
				}
				ui.Box().Style(s.Width(s.Fill), s.Padding(0, rc.cardPadX(), 10, leftPad)).Children(func() {
					ui.Text(errText).Style(
						s.Width(s.Fill),
						s.FontSize(12),
						s.LineHeight(1.4),
						s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
					)
				})
			})
		})
	}
	return it
}

func (w *SettingsWindow) renderSyncStatusStrip(rc *renderCtx, enabledSig *ui.Signal[bool]) {
	ss := w.syncState

	channelLabel := func() string {
		st := ss.status.Get()
		enabled := enabledSig.Get()
		switch {
		case st.Channel == "unavailable" || (enabled && !st.ICloudAvailable):
			return i18n.T("settings.sync.channelUnavailable")
		case st.Channel == "icloud" || (enabled && st.ICloudAvailable):
			return i18n.T("settings.sync.channelICloud")
		default:
			return i18n.T("settings.sync.channelOff")
		}
	}

	statusSummary := func() string {
		st := ss.status.Get()
		enabled := enabledSig.Get()
		if st.Syncing || ss.manualSyncing.Get() {
			return i18n.T("settings.sync.statusSyncing")
		}
		if !enabled && st.Channel != "icloud" {
			return i18n.T("settings.sync.statusOff")
		}
		if !st.ICloudAvailable {
			return i18n.T("settings.sync.statusUnavailable")
		}
		if st.LastSyncedAt > 0 {
			ts := time.UnixMilli(st.LastSyncedAt).Local().Format("15:04:05")
			return i18n.Tf("settings.sync.statusLastSynced", map[string]any{"time": ts})
		}
		return i18n.T("settings.sync.statusReady")
	}

	errText := func() string {
		if e := strings.TrimSpace(ss.status.Get().LastError); e != "" {
			return e
		}
		if ss.actionIsErr.Get() {
			return strings.TrimSpace(ss.actionFeedback.Get())
		}
		return ""
	}

	ui.Row().
		Label("Sync v2 Status Strip").
		Style(
			s.Width(s.Fill),
			s.Padding(2, 0),
			s.BorderWidth(0),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(10),
			s.Wrap(true),
		).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				ui.Badge(channelLabel).Style(
					s.Height(22),
					s.Padding(0, 8),
					s.Radius(999),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.FontSize(11.5),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.NoShrink(true),
					s.Dynamic(func() s.Attr {
						sc := rc.sc()
						st := ss.status.Get()
						enabled := enabledSig.Get()
						switch {
						case st.Channel == "unavailable" || (enabled && !st.ICloudAvailable):
							return s.Of(s.Background(sc.warning.Alpha(0.14)), s.TextColor(sc.warning))
						case st.Channel == "icloud" || (enabled && st.ICloudAvailable):
							return s.Of(s.Background(sc.positive.Alpha(0.14)), s.TextColor(sc.positive))
						default:
							return s.Of(s.Background(sc.mutedBg), s.TextColor(sc.textSecondary))
						}
					}),
				)

				ui.Badge(i18n.T("settings.sync.e2eeAlwaysOnBadge")).
					Style(kubaiBadgeStyle(rc.sc, "positive"), s.NoShrink(true))

				ui.Text(statusSummary).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.FontFeatures("tnum"),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)

				ui.Show(func() bool { return ss.status.Get().PendingCount > 0 }, func() {
					ui.Badge(func() string {
						return i18n.Tf("settings.sync.pendingBadge", map[string]any{"count": ss.status.Get().PendingCount})
					}).Style(kubaiBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
				})

				ui.Show(func() bool { return ss.status.Get().ClockDriftWarn }, func() {
					ui.Badge(i18n.T("settings.sync.clockDriftBadge")).
						Style(kubaiBadgeStyle(rc.sc, "warning"), s.NoShrink(true))
				})
			})

			ui.Show(func() bool { return errText() != "" }, func() {
				ui.Text(errText).Style(
					s.Width(s.Fill),
					s.FontSize(11.5),
					s.LineHeight(1.38),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().danger) }),
				)
			})
		})

		ui.ButtonBase().
			Label(i18n.T("settings.sync.manualSyncBtn")).
			Tooltip(i18n.T("settings.sync.manualSyncBtn")).
			Style(
				kubaiSecondaryBtnStyle(rc.sc),
				s.Height(28),
				s.MinHeight(28),
				s.Padding(0, 11),
				s.Gap(6),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.NoShrink(true),
			).
			Disabled(func() bool {
				return ss.manualSyncing.Get() || ss.status.Get().Syncing || !ss.hasController.Get()
			}).
			OnClick(func() {
				if ss.manualSyncing.Peek() {
					return
				}
				ss.manualSyncing.Set(true)
				ss.actionIsErr.Set(false)
				ss.actionFeedback.Set("")
				if !mygo.App.IsReady() {
					_ = ss.SyncNow(context.Background())
					ss.manualSyncing.Set(false)
					return
				}
				go func() {
					_ = ss.SyncNow(context.Background())
					ss.w.postMain(func() { ss.manualSyncing.Set(false) })
				}()
			}).
			Children(func() {
				kubaiLineIconView("rotate-cw", 13, 1.75, kubaiMutedIconColor)
				ui.Text(func() string {
					if ss.manualSyncing.Get() || ss.status.Get().Syncing {
						return i18n.T("settings.sync.statusSyncing")
					}
					if errText() != "" {
						return i18n.T("settings.sync.retrySyncBtn")
					}
					return i18n.T("settings.sync.manualSyncBtn")
				}).Style(
					s.FontSize(12),
					s.FontWeight(s.Medium),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)
			})
	})
}

func formatDevicePlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "darwin", "macos":
		return "macOS"
	case "ios":
		return "iOS"
	case "ipados":
		return "iPadOS"
	case "tvos":
		return "tvOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "android":
		return "Android"
	default:
		if p := strings.TrimSpace(platform); p != "" {
			return p
		}
		return "Device"
	}
}

func formatDeviceLastSeen(ms int64) string {
	if ms <= 0 {
		return i18n.T("settings.sync.deviceLastSeenUnknown")
	}
	diff := time.Since(time.UnixMilli(ms))
	var rel string
	switch {
	case diff < time.Minute:
		rel = i18n.T("settings.sync.timeJustNow")
	case diff < time.Hour:
		rel = i18n.Tf("settings.sync.timeMinsAgo", map[string]any{"count": int(diff / time.Minute)})
	case diff < 24*time.Hour:
		rel = i18n.Tf("settings.sync.timeHoursAgo", map[string]any{"count": int(diff / time.Hour)})
	case diff < 30*24*time.Hour:
		rel = i18n.Tf("settings.sync.timeDaysAgo", map[string]any{"count": int(diff / (24 * time.Hour))})
	default:
		rel = i18n.Tf("settings.sync.timeMonthsAgo", map[string]any{"count": max(1, int(diff/(30*24*time.Hour)))})
	}
	return i18n.Tf("settings.sync.deviceLastSeen", map[string]any{"time": rel})
}

func isCurrentSyncDevice(dev syncv2.DeviceInfo, currentDeviceID string) bool {
	return currentDeviceID != "" && strings.TrimSpace(dev.DeviceID) == currentDeviceID
}

func orderSyncDevices(devices []syncv2.DeviceInfo, currentDeviceID string) []syncv2.DeviceInfo {
	if len(devices) <= 1 || currentDeviceID == "" {
		return devices
	}
	ordered := make([]syncv2.DeviceInfo, 0, len(devices))
	for _, dev := range devices {
		if isCurrentSyncDevice(dev, currentDeviceID) {
			ordered = append(ordered, dev)
		}
	}
	if len(ordered) == 0 {
		return devices
	}
	for _, dev := range devices {
		if !isCurrentSyncDevice(dev, currentDeviceID) {
			ordered = append(ordered, dev)
		}
	}
	return ordered
}

func (w *SettingsWindow) renderSyncDevicesCardRows(rc *renderCtx) {
	ss := w.syncState
	confirmOpen := ui.NewSignal(false)
	confirmDev := ui.NewSignal(syncv2.DeviceInfo{})

	ui.Dynamic(func() {
		st := ss.status.Get()
		currentDeviceID := strings.TrimSpace(st.CurrentDeviceID)
		devices := orderSyncDevices(st.Devices, currentDeviceID)
		padX := rc.cardPadX()

		if len(devices) == 0 {
			message := i18n.T("settings.sync.devicesEmpty")
			if waitingForICloud(st) || st.Syncing {
				message = i18n.T("settings.sync.statusSyncing")
			}
			ui.Row().
				Style(
					s.Width(s.Fill),
					s.MinHeight(rc.rowMinHeight()),
					s.Padding(rc.rowPadY(), padX),
					s.Align(s.Center),
				).Children(func() {
				ui.Text(message).Style(
					s.Width(s.Fill),
					s.FontSize(13),
					s.LineHeight(1.42),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
				)
			})
			return
		}

		hairlineInset := settingsCardIconInset
		if rc.embedded {
			hairlineInset = settingsEmbeddedCardIconInset
		}

		ui.Column().
			Label("Synced Devices List").
			Style(s.Width(s.Fill)).
			Children(func() {
				for i, d := range devices {
					dev := d
					isCurrent := isCurrentSyncDevice(dev, currentDeviceID)
					devID := strings.TrimSpace(dev.DeviceID)
					devName := strings.TrimSpace(dev.Name)
					if devName == "" {
						devName = devID
					}
					platKey := strings.ToLower(strings.TrimSpace(dev.Platform))

					if i > 0 {
						renderInsetHairline(rc, hairlineInset, devName)
					}

					metaParts := []string{formatDevicePlatform(dev.Platform)}
					if isCurrent {
						metaParts = append(metaParts, i18n.T("settings.sync.currentDeviceBadge"))
					}
					if ver := strings.TrimSpace(dev.AppVersion); ver != "" {
						metaParts = append(metaParts, "v"+ver)
					}
					metaParts = append(metaParts, formatDeviceLastSeen(dev.LastSeenAt))
					metaLine := strings.Join(metaParts, " · ")

					ui.Row().
						Label("Synced Device "+devName).
						Style(
							s.Width(s.Fill),
							s.MinHeight(rc.rowMinHeight()),
							s.Padding(rc.rowPadY(), padX),
							s.Align(s.Center),
							s.Gap(rc.rowIconGap()),
							ui.Animate(settingsRowTransition),
							s.Dynamic(func() s.Attr {
								return s.Hover(s.Background(rc.rowHoverBg(rc.sc())))
							}),
						).Children(func() {
						// Platform-matched device icon well matching standard Settings rows.
						if rc.embedded {
							ui.Box().
								Role(ui.RoleNone).
								Style(
									s.Width(settingsEmbeddedIconWellSize),
									s.Height(settingsEmbeddedIconWellSize),
									s.Radius(settingsEmbeddedIconWellSize/2),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
									s.Dynamic(func() s.Attr {
										if rc.sc().dark {
											return s.Background(s.RGBA(255, 255, 255, 0.06))
										}
										return s.Background(s.RGBA(0, 0, 0, 0.05))
									}),
								).Children(func() {
								syncDeviceIconView(platKey, 15, rc.sc)
							})
						} else {
							ui.Box().
								Role(ui.RoleNone).
								Style(
									s.Width(settingsCardIconBoxSize),
									s.Height(settingsCardIconBoxSize),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.NoShrink(true),
								).Children(func() {
								syncDeviceIconView(platKey, 16, rc.sc)
							})
						}

						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(devName).Style(
								s.FontSize(13.5),
								s.FontWeight(s.Semibold),
								s.SingleLine(true),
								s.Ellipsis("…"),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
							)
							ui.Text(metaLine).Style(
								s.FontSize(12),
								s.LineHeight(1.38),
								s.FontFeatures("tnum"),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
							)
						})

						if isCurrent {
							ui.Show(func() bool { return ss.hasController.Get() }, func() {
								ui.ButtonBase().
									FocusRing(false).
									Label(i18n.T("settings.sync.manualSyncBtn")).
									Tooltip(i18n.T("settings.sync.manualSyncBtn")).
									Style(
										kubaiSecondaryBtnStyle(rc.sc),
										s.Height(28),
										s.MinHeight(28),
										s.Padding(0, 10),
										s.Align(s.Center),
										s.Justify(s.Center),
										s.NoShrink(true),
									).
									Disabled(func() bool {
										return ss.manualSyncing.Get() || ss.status.Get().Syncing || !ss.hasController.Get()
									}).
									OnClick(func() {
										if ss.manualSyncing.Peek() {
											return
										}
										ss.manualSyncing.Set(true)
										ss.actionIsErr.Set(false)
										ss.actionFeedback.Set("")
										if !mygo.App.IsReady() {
											_ = ss.SyncNow(context.Background())
											ss.manualSyncing.Set(false)
											return
										}
										go func() {
											_ = ss.SyncNow(context.Background())
											ss.w.postMain(func() { ss.manualSyncing.Set(false) })
										}()
									}).
									Children(func() {
										ui.Text(func() string {
											if ss.manualSyncing.Get() || ss.status.Get().Syncing {
												return i18n.T("settings.sync.statusSyncing")
											}
											if strings.TrimSpace(ss.status.Get().LastError) != "" {
												return i18n.T("common.retry")
											}
											return i18n.T("settings.sync.manualSyncBtn")
										}).
											Role(ui.RoleNone).
											Style(
												s.FontSize(12),
												s.FontWeight(s.Medium),
												s.SingleLine(true),
												s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
											)
									})
							})
						} else if devID != "" {
							ui.Button(i18n.T("common.remove")).
								Label(i18n.Tf("settings.sync.removeDeviceLabel", map[string]any{"name": devName})).
								Style(kubaiDangerBtnStyle(rc.sc), s.Height(28), s.MinHeight(28), s.Padding(0, 10), s.NoShrink(true)).
								Disabled(func() bool { return ss.removingDevice.Get() == devID || !ss.hasController.Get() }).
								OnClick(func() {
									confirmDev.Set(dev)
									confirmOpen.Set(true)
								})
						}
					})
				}
			})
	})

	studio.ConfirmDialog(confirmOpen, rc.studioColors, studio.ConfirmDialogOptions{
		Label:       "Remove Synced Device Confirm",
		TitleFn:     func() string { return i18n.Tf("settings.sync.removeDeviceLabel", map[string]any{"name": strings.TrimSpace(confirmDev.Get().Name)}) },
		ShowClose:   true,
		CloseLabel:  i18n.T("common.close"),
		CancelText:  i18n.T("common.cancel"),
		ConfirmText: i18n.T("common.remove"),
		ConfirmLabel: "Confirm Remove Synced Device",
		Danger:      true,
		Body: func() {
			ui.Text(func() string {
				d := confirmDev.Get()
				name := strings.TrimSpace(d.Name)
				if name == "" {
					name = strings.TrimSpace(d.DeviceID)
				}
				return i18n.Tf("settings.sync.removeDeviceConfirmDesc", map[string]any{"name": name})
			}).Style(
				s.Width(s.Fill),
				s.FontSize(13),
				s.LineHeight(1.5),
				s.TextAlign(s.Start),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
			)
		},
		OnConfirm: func() {
			d := confirmDev.Peek()
			devID := strings.TrimSpace(d.DeviceID)
			confirmOpen.Set(false)
			if devID == "" || ss.removingDevice.Peek() == devID {
				return
			}
			ss.removingDevice.Set(devID)
			if !mygo.App.IsReady() {
				_ = ss.RemoveDevice(context.Background(), d)
				ss.removingDevice.Set("")
				return
			}
			go func() {
				_ = ss.RemoveDevice(context.Background(), d)
				ss.w.postMain(func() { ss.removingDevice.Set("") })
			}()
		},
	})
}

func (w *SettingsWindow) renderSyncDevicesBlock(rc *renderCtx) {
	w.renderSyncDevicesCardRows(rc)
}

func (w *SettingsWindow) renderSyncDevicesBlockLegacyUnused(rc *renderCtx) {
	ss := w.syncState

	ui.Dynamic(func() {
		st := ss.status.Get()
		currentDeviceID := strings.TrimSpace(st.CurrentDeviceID)
		devices := orderSyncDevices(st.Devices, currentDeviceID)
		if len(devices) == 0 {
			ui.Text(i18n.T("settings.sync.devicesEmpty")).Style(
				s.Width(s.Fill),
				s.FontSize(12),
				s.LineHeight(1.42),
				s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
			)
			return
		}

		ui.Column().
			Label("Synced Devices List").
			Style(
				s.Width(s.Fill),
				s.BorderWidth(0),
			).Children(func() {
			for i, dev := range devices {
				dev := dev
				isCurrent := isCurrentSyncDevice(dev, currentDeviceID)
				if i > 0 {
					ui.Divider().Role(ui.RoleNone).Style(s.Dynamic(func() s.Attr {
						return s.Background(rc.sc().hairline)
					}))
				}
				topPad := float32(9)
				bottomPad := float32(9)
				if i == 0 {
					topPad = 2
				}
				if i == len(devices)-1 {
					bottomPad = 2
				}
				ui.Row().
					Style(
						s.Width(s.Fill),
						s.Padding(topPad, 0, bottomPad, 0),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(10),
						s.Wrap(true),
					).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
							name := strings.TrimSpace(dev.Name)
							if name == "" {
								name = dev.DeviceID
							}
							ui.Text(name).Style(
								s.FontSize(12.5),
								s.FontWeight(s.Semibold),
								s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
							)
							if isCurrent {
								ui.Badge(i18n.T("settings.sync.currentDeviceBadge")).
									Style(kubaiBadgeStyle(rc.sc, "brand"), s.NoShrink(true))
							}
							ui.Badge(formatDevicePlatform(dev.Platform)).
								Style(kubaiBadgeStyle(rc.sc, ""), s.NoShrink(true))
							if ver := strings.TrimSpace(dev.AppVersion); ver != "" {
								ui.Text(ver).Style(
									s.FontSize(11),
									s.FontFeatures("tnum"),
									s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textMuted) }),
								)
							}
						})
						ui.Text(formatDeviceLastSeen(dev.LastSeenAt)).Style(
							s.FontSize(11.5),
							s.FontFeatures("tnum"),
							s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textSecondary) }),
						)
					})

					if !isCurrent {
						removeName := strings.TrimSpace(dev.Name)
						if removeName == "" {
							removeName = dev.DeviceID
						}
						ui.Button(i18n.T("common.remove")).
							Label(i18n.Tf("settings.sync.removeDeviceLabel", map[string]any{"name": removeName})).
							Style(kubaiDangerBtnStyle(rc.sc), s.Height(28), s.MinHeight(28), s.Padding(0, 11), s.NoShrink(true)).
							Disabled(func() bool {
								return !ss.hasController.Get() || ss.removingDevice.Get() == dev.DeviceID
							}).
							OnClick(func() {
								if ss.removingDevice.Peek() != "" {
									return
								}
								ss.removingDevice.Set(dev.DeviceID)
								if !mygo.App.IsReady() {
									_ = ss.RemoveDevice(context.Background(), dev)
									return
								}
								go func() {
									_ = ss.RemoveDevice(context.Background(), dev)
								}()
							})
					}
				})
			}
		})
	})
}

func (w *SettingsWindow) renderSyncBackupBlock(rc *renderCtx) {
	ss := w.syncState

	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Button(i18n.T("settings.sync.backupExportBtn")).
				Label(i18n.T("settings.sync.backupExportBtn")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool { return ss.backupBusy.Get() || !ss.hasController.Get() }).
				OnClick(func() {
					ss.backupMsg.Set("")
					if ss.backupPanelMode.Peek() == "export" {
						ss.backupPanelMode.Set("")
					} else {
						ss.backupPanelMode.Set("export")
					}
				})

			ui.Button(i18n.T("settings.sync.backupImportBtn")).
				Label(i18n.T("settings.sync.backupImportBtn")).
				Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
				Disabled(func() bool { return ss.backupBusy.Get() || !ss.hasController.Get() }).
				OnClick(func() {
					ss.backupMsg.Set("")
					if ss.backupPanelMode.Peek() == "import" {
						ss.backupPanelMode.Set("")
					} else {
						ss.backupPanelMode.Set("import")
					}
				})
		})

		ui.Show(func() bool { return ss.backupPanelMode.Get() != "" }, func() {
			ui.Column().
				Label("Sync Backup Panel").
				Style(
					s.Width(s.Fill),
					s.Padding(12, 14),
					s.Radius(12),
					s.BorderWidth(0),
					s.Gap(10),
					s.Dynamic(func() s.Attr {
						return s.Background(rc.sc().mutedBg)
					}),
				).Children(func() {
				ui.Text(func() string {
					if ss.backupPanelMode.Get() == "import" {
						return i18n.T("settings.sync.backupImportTitle")
					}
					return i18n.T("settings.sync.backupExportTitle")
				}).Style(
					s.FontSize(12.5),
					s.FontWeight(s.Semibold),
					s.Dynamic(func() s.Attr { return s.TextColor(rc.sc().textPrimary) }),
				)

				// File path + Browse row
				pathAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Gap(6)}
				minW := float32(0)
				if rc.isCompact() {
					pathAttrs = append(pathAttrs, s.Wrap(true))
					minW = 140
				}
				ui.Row().Style(pathAttrs...).Children(func() {
					ui.TextInput(ss.backupPath).
						Label(i18n.T("settings.sync.backupPathLabel")).
						Placeholder(i18n.T("settings.sync.backupPathPlaceholder")).
						Style(s.Grow(1), s.MinWidth(minW), kubaiInputStyle(rc.sc))

					ui.Button(i18n.T("settings.sync.backupBrowseBtn")).
						Label(i18n.T("settings.sync.backupBrowseBtn")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							if !mygo.App.IsReady() {
								return
							}
							mode := ss.backupPanelMode.Peek()
							go func() {
								if mode == "import" {
									paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
										Parent:  w.Window(),
										Title:   i18n.T("settings.sync.backupImportTitle"),
										Filters: []mygo.FileFilter{{Name: "BeePlayer Backup", Extensions: []string{"beebackup"}}},
									})
									if err == nil && len(paths) > 0 && paths[0] != "" {
										ss.w.postMain(func() { ss.backupPath.Set(paths[0]) })
									}
									return
								}
								p, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
									Parent:      w.Window(),
									DefaultPath: "beeplayer-backup.beebackup",
								})
								if err == nil && p != "" {
									ss.w.postMain(func() { ss.backupPath.Set(p) })
								}
							}()
						})
				})

				ui.TextInput(ss.backupPassword).
					Password(true).
					Label(i18n.T("settings.sync.backupKeyInputLabel")).
					Placeholder(i18n.T("settings.sync.backupPassphrasePlaceholder")).
					Style(s.Width(s.Fill), s.MinWidth(0), kubaiInputStyle(rc.sc))

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(6), s.Wrap(true)).Children(func() {
					ui.Button(i18n.T("common.cancel")).
						Label(i18n.T("common.cancel")).
						Style(kubaiSecondaryBtnStyle(rc.sc), s.NoShrink(true)).
						OnClick(func() {
							ss.backupPassword.Set("")
							ss.backupPanelMode.Set("")
						})

					runBackup := func() {
						if ss.backupBusy.Peek() {
							return
						}
						mode := ss.backupPanelMode.Peek()
						path := ss.backupPath.Peek()
						pass := ss.backupPassword.Peek()
						ss.backupBusy.Set(true)
						run := func() {
							if mode == "import" {
								_ = ss.ImportBackup(context.Background(), path, pass)
							} else {
								_ = ss.ExportBackup(context.Background(), path, pass)
							}
							ss.w.postMain(func() { ss.backupBusy.Set(false) })
						}
						if !mygo.App.IsReady() {
							run()
							return
						}
						go run()
					}

					ui.Show(func() bool { return ss.backupPanelMode.Get() == "export" }, func() {
						ui.PrimaryButton(i18n.T("settings.sync.backupConfirmExportBtn")).
							Label(i18n.T("settings.sync.backupConfirmExportBtn")).
							Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
							Disabled(func() bool { return ss.backupBusy.Get() || !ss.hasController.Get() }).
							OnClick(runBackup)
					})

					ui.Show(func() bool { return ss.backupPanelMode.Get() == "import" }, func() {
						ui.PrimaryButton(i18n.T("settings.sync.backupConfirmImportBtn")).
							Label(i18n.T("settings.sync.backupConfirmImportBtn")).
							Style(kubaiPrimaryBtnStyle(rc.sc), s.NoShrink(true)).
							Disabled(func() bool { return ss.backupBusy.Get() || !ss.hasController.Get() }).
							OnClick(runBackup)
					})
				})
			})
		})

		ui.Show(func() bool { return ss.backupMsg.Get() != "" }, func() {
			ui.Text(ss.backupMsg).Style(
				s.Width(s.Fill),
				s.FontSize(11.5),
				s.FontWeight(s.Medium),
				s.Dynamic(func() s.Attr {
					if ss.backupIsErr.Get() {
						return s.TextColor(rc.sc().danger)
					}
					return s.TextColor(rc.sc().positive)
				}),
			)
		})
	})
}
