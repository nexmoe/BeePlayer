package agentpane

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nexmoe/BeePlayer/internal/agent"
	"github.com/nexmoe/BeePlayer/internal/i18n"
)

func shareFileStem(title string) string {
	title = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return ' '
		}
		return r
	}, title)
	stem := strings.TrimRight(strings.Join(strings.Fields(title), " "), ". ")
	// Leave room for the brand, page number and extension on byte-limited filesystems.
	for i, n := 0, 0; i < len(stem); n++ {
		if n >= 80 || i >= 200 {
			stem = stem[:i]
			break
		}
		_, size := utf8.DecodeRuneInString(stem[i:])
		i += size
	}
	if stem == "" {
		return "BeePlayer"
	}
	if !strings.Contains(stem, "via BeePlayer") {
		stem += " via BeePlayer"
	}
	return stem
}

// File pickers and encoding can both block. Only mutate dialog signals on
// the owning window, and keep cancellation distinct from a successful save.
func (d *shareDialog) perform(action string, count int) {
	v := d.preview.Peek()
	if d.busy.Peek() != "" || v == nil {
		return
	}
	var anchor ui.Rect
	title := i18n.T("sidebar.agent.export.saveTitle")
	if action == "share" {
		anchor = d.native.Bounds()
	}
	if action == "split" {
		title = i18n.T("sidebar.agent.share.downloadSplit")
		d.busy.Set("download")
	} else {
		d.busy.Set(action)
	}
	go func() {
		done, err := d.export(v.card, action, title, count, anchor)
		d.ctx.Post(func() {
			if d.closed {
				return
			}
			d.busy.Set("")
			if err != nil {
				switch action {
				case "copy":
					d.notice(i18n.T("sidebar.agent.share.copyFailed"), true)
				case "download", "split":
					d.notice(i18n.T("sidebar.agent.share.saveFailed"), true)
				case "share":
					d.notice(i18n.T("sidebar.agent.share.nativeFailed"), true)
				}
			} else if done {
				switch action {
				case "copy":
					d.notice(i18n.T("sidebar.agent.share.copied"), false)
				case "download", "split":
					d.split.Set(false)
					d.notice(i18n.T("sidebar.agent.share.saved"), false)
				}
			}
		})
	}()
}

func (d *shareDialog) export(card *agent.ShareCard, action, title string, count int, anchor ui.Rect) (bool, error) {
	a := d.workspace
	a.mu.RLock()
	copyImage, saveFile, pickFolder := a.copyImageFn, a.saveFileFn, a.pickShareFolderFn
	a.mu.RUnlock()
	if action == "split" {
		var directory string
		var err error
		if pickFolder != nil {
			directory, err = pickFolder()
		} else if mygo.App.IsReady() {
			var paths []string
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: true, CreateDirectories: true})
			if len(paths) > 0 {
				directory = paths[0]
			}
		} else {
			return false, errors.ErrUnsupported
		}
		if err != nil || directory == "" {
			return false, err
		}
		_, err = card.SavePages(directory, d.stem, count)
		return err == nil, err
	}
	raw, err := card.PNG()
	if err != nil {
		return false, err
	}
	name := d.stem + ".png"
	switch action {
	case "copy":
		if copyImage != nil {
			err = copyImage(raw)
		} else if mygo.App.IsReady() {
			err = mygo.Clipboard.WriteImage(raw)
		} else {
			err = errors.ErrUnsupported
		}
		return err == nil, err
	case "download":
		var path string
		if saveFile != nil {
			path, err = saveFile(name, raw)
		} else if mygo.App.IsReady() {
			path, err = saveExport(title, name, raw)
		} else {
			err = errors.ErrUnsupported
		}
		return path != "" && err == nil, err
	case "share":
		if !mygo.App.IsReady() {
			return false, errors.ErrUnsupported
		}
		err = shareNativeImage(name, raw, anchor)
		return err == nil, err
	}
	return false, errors.ErrUnsupported
}

func shareNativeImage(name string, raw []byte, anchor ui.Rect) error {
	dir, err := os.MkdirTemp("", "beeplayer-share-")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if err = os.WriteFile(path, raw, 0600); err == nil {
		err = mygo.Share(mygo.ShareOptions{
			Files: []string{path}, X: float64(anchor.X), Y: float64(anchor.Y),
			Width: float64(anchor.W), Height: float64(anchor.H),
		})
	}
	// Share returns when the picker opens, before the recipient reads the file.
	if err == nil {
		time.AfterFunc(time.Hour, func() { _ = os.RemoveAll(dir) })
	} else {
		_ = os.RemoveAll(dir)
	}
	return err
}
