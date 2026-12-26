package plugin

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/MoeForge/moejs/engine"
)

type DetailSection struct {
	ID, Title string
	LoadFile  func(context.Context, map[string]any) ([]byte, error)
}

type LibraryHost interface {
	RegisterDetailSection(DetailSection) error
	UnregisterDetailSection(string) error
}

func (i *PluginInstance) registerDetailSection(object *extensionObject, id string) (func() error, error) {
	if i.opts.Library == nil {
		return nil, errors.New("library host unavailable")
	}
	title, err := object.text("title")
	if err != nil {
		return nil, err
	}
	file, err := i.rt.Get(object.object, "loadFile")
	if err != nil {
		return nil, err
	}
	static := ""
	switch {
	case file.IsString():
		static = file.String()
		if !validDetailFile(static) {
			return nil, fs.ErrPermission
		}
	case engine.IsCallable(file):
		object.methods["loadFile"] = file
	default:
		return nil, fs.ErrInvalid
	}
	section := DetailSection{ID: id, Title: title, LoadFile: func(ctx context.Context, item map[string]any) ([]byte, error) {
		name := static
		if name == "" {
			if err := object.call(ctx, "loadFile", item, &name); err != nil {
				return nil, err
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !validDetailFile(name) {
			return nil, fs.ErrPermission
		}
		f, err := i.root.Open(strings.TrimPrefix(name, "@plugin/"))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fs.ErrInvalid
		}
		const maxPage = 2 << 20
		data, err := io.ReadAll(io.LimitReader(f, maxPage+1))
		if len(data) > maxPage {
			return nil, errors.New("plugin detail page exceeds size limit")
		}
		return data, err
	}}
	if err := i.opts.Library.RegisterDetailSection(section); err != nil {
		return nil, err
	}
	return func() error { return i.opts.Library.UnregisterDetailSection(id) }, nil
}

func validDetailFile(name string) bool {
	name = strings.TrimPrefix(name, "@plugin/")
	nameLower := strings.ToLower(name)
	return fs.ValidPath(name) && !strings.Contains(name, "\\") &&
		(strings.HasSuffix(nameLower, ".html") || strings.HasSuffix(nameLower, ".htm"))
}
