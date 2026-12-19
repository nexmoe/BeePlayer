package plugin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/MoeForge/moejs"
)

func (i *PluginInstance) fileAPI() map[string]any {
	bind := func(fn func([]moejs.Value) (any, error)) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.sandbox == nil {
				return moejs.Undefined(), errors.New("file-system permission or sandbox unavailable")
			}
			v, e := fn(a)
			if e != nil {
				return moejs.Undefined(), e
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}
	}
	name := func(a []moejs.Value) string { return moejs.Arg(a, 0).String() }
	return map[string]any{
		"exists": bind(func(a []moejs.Value) (any, error) {
			_, e := i.sandbox.Stat(name(a))
			if errors.Is(e, os.ErrNotExist) {
				return false, nil
			}
			return e == nil, e
		}),
		"read": bind(func(a []moejs.Value) (any, error) { b, e := i.sandbox.ReadFile(name(a)); return string(b), e }),
		"write": bind(func(a []moejs.Value) (any, error) {
			p := name(a)
			if !strings.HasPrefix(p, "@data/") && !strings.HasPrefix(p, "@tmp/") {
				return nil, errors.New("write is limited to data and temporary files")
			}
			return nil, i.sandbox.WriteFile(p, []byte(moejs.Arg(a, 1).String()), 0600)
		}),
		"delete": bind(func(a []moejs.Value) (any, error) {
			p := name(a)
			if !strings.HasPrefix(p, "@data/") && !strings.HasPrefix(p, "@tmp/") {
				return nil, errors.New("delete is limited to data and temporary files")
			}
			return nil, i.sandbox.Remove(p)
		}),
		"showInFinder": bind(func(a []moejs.Value) (any, error) {
			if i.opts.Utility == nil {
				return nil, errors.New("UI utility host unavailable")
			}
			path, e := i.resolvedPath(name(a))
			if e != nil {
				return nil, e
			}
			return nil, i.opts.Utility.ShowInFinder(path)
		}),
		"trash": bind(func(a []moejs.Value) (any, error) {
			if i.opts.Utility == nil {
				return nil, errors.New("UI utility host unavailable")
			}
			path, e := i.resolvedPath(name(a))
			if e != nil {
				return nil, e
			}
			return nil, i.opts.Utility.TrashFile(path)
		}),
		"list": bind(func(a []moejs.Value) (any, error) {
			f, e := i.sandbox.Open(name(a))
			if e != nil {
				return nil, e
			}
			defer f.Close()
			entries, e := f.ReadDir(-1)
			if e != nil {
				return nil, e
			}
			out := make([]map[string]any, 0, len(entries))
			for _, entry := range entries {
				out = append(out, map[string]any{"filename": entry.Name(), "path": "/" + entry.Name(), "isDir": entry.IsDir()})
			}
			return out, nil
		}),
		"handle": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			if i.sandbox == nil {
				return moejs.Undefined(), errors.New("file-system permission or sandbox unavailable")
			}
			p, mode := name(a), moejs.Arg(a, 1).String()
			flags := os.O_RDONLY
			if mode == "write" {
				if !strings.HasPrefix(p, "@data/") && !strings.HasPrefix(p, "@tmp/") {
					return moejs.Undefined(), errors.New("write is limited to data and temporary files")
				}
				flags = os.O_WRONLY
			} else if mode != "read" {
				return moejs.Undefined(), errors.New("invalid handle mode")
			}
			f, e := i.sandbox.OpenFile(p, flags, 0600)
			if e != nil {
				return moejs.Undefined(), e
			}
			i.files[f] = struct{}{}
			v, e := i.rt.FromGo(i.fileHandle(f))
			if e != nil {
				delete(i.files, f)
				f.Close()
			}
			return v, e
		}),
	}
}
func (i *PluginInstance) fileHandle(f *os.File) map[string]any {
	bind := func(fn func([]moejs.Value) (any, error)) moejs.NativeFunc {
		return func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
			v, e := fn(a)
			if e != nil {
				return moejs.Undefined(), e
			}
			if v == nil {
				return moejs.Undefined(), nil
			}
			return i.rt.FromGo(v)
		}
	}
	read := func(n int64) (any, error) {
		if n < 0 || n > 16<<20 {
			return nil, errors.New("invalid read length")
		}
		b, e := io.ReadAll(io.LimitReader(f, n))
		if e != nil {
			return nil, e
		}
		buffer, e := i.rt.FromGo(b)
		if e != nil {
			return nil, e
		}
		script, e := moejs.CompileScript("<byte-array>", `(function(buffer){return new Uint8Array(buffer)})`)
		if e != nil {
			return nil, e
		}
		fn, e := i.rt.RunScript(script)
		if e != nil {
			return nil, e
		}
		return i.rt.CallFunction(fn, moejs.Undefined(), buffer)
	}
	return map[string]any{
		"offset": bind(func([]moejs.Value) (any, error) { return f.Seek(0, io.SeekCurrent) }),
		"seekTo": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			var n int64
			switch x := v.(type) {
			case int64:
				n = x
			case float64:
				n = int64(x)
			default:
				return nil, errors.New("invalid offset")
			}
			if n < 0 {
				return nil, errors.New("invalid offset")
			}
			_, e = f.Seek(n, io.SeekStart)
			return nil, e
		}),
		"seekToEnd": bind(func([]moejs.Value) (any, error) { _, e := f.Seek(0, io.SeekEnd); return nil, e }),
		"read": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			switch x := v.(type) {
			case int64:
				return read(x)
			case float64:
				return read(int64(x))
			default:
				return nil, fmt.Errorf("invalid length")
			}
		}),
		"readToEnd": bind(func([]moejs.Value) (any, error) {
			stat, e := f.Stat()
			if e != nil {
				return nil, e
			}
			offset, e := f.Seek(0, io.SeekCurrent)
			if e != nil {
				return nil, e
			}
			remaining := stat.Size() - offset
			if remaining < 0 {
				remaining = 0
			}
			if remaining > 16<<20 {
				return nil, errors.New("file exceeds maximum read size")
			}
			return read(remaining)
		}),
		"write": bind(func(a []moejs.Value) (any, error) {
			v, e := i.rt.ToGo(moejs.Arg(a, 0))
			if e != nil {
				return nil, e
			}
			var data []byte
			switch x := v.(type) {
			case string:
				data = []byte(x)
			case []byte:
				data = x
			case []any:
				data = make([]byte, len(x))
				for n, item := range x {
					switch v := item.(type) {
					case int64:
						if v < 0 || v > 255 {
							return nil, errors.New("byte out of range")
						}
						data[n] = byte(v)
					default:
						return nil, errors.New("invalid byte")
					}
				}
			default:
				return nil, errors.New("expected string or byte array")
			}
			_, e = f.Write(data)
			return nil, e
		}),
		"close": bind(func([]moejs.Value) (any, error) { delete(i.files, f); return nil, f.Close() }),
	}
}
