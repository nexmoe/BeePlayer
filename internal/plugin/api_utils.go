package plugin

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/nexmoe/BeePlayer/internal/platform"
)

func (i *PluginInstance) resolvedPath(virtual string) (string, error) {
	if i.sandbox == nil {
		return "", errors.New("file-system permission or sandbox unavailable")
	}
	root, rel, err := i.sandbox.path(virtual)
	if err != nil {
		return "", err
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", err
	}
	f.Close()
	base, err := filepath.EvalSymlinks(root.Name())
	if err != nil {
		return "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(base, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	r, err := filepath.Rel(base, target)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", errors.New("path outside sandbox")
	}
	return target, nil
}

type execOutput struct {
	buf  bytes.Buffer
	max  int
	hook func(string)
}

func (o *execOutput) Write(p []byte) (int, error) {
	if o.buf.Len()+len(p) > o.max {
		return 0, errors.New("command output limit exceeded")
	}
	n, e := o.buf.Write(p)
	if n > 0 && o.hook != nil {
		o.hook(string(p[:n]))
	}
	return n, e
}

func (i *PluginInstance) utilsAPI() map[string]any {
	return i.utilsForPlatform(platform.IsMobile())
}

func (i *PluginInstance) utilsForPlatform(mobile bool) map[string]any {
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
	ui := func() (UIUtilityHost, error) {
		if i.opts.Utility == nil {
			return nil, errors.New("UI utility host unavailable")
		}
		return i.opts.Utility, nil
	}
	permitted := func() error {
		if !i.opts.Manifest.HasPermission(PermissionFileSystem) {
			return errors.New("file-system permission required")
		}
		return nil
	}
	alert := func() error {
		if !i.opts.Manifest.HasPermission(PermissionShowAlert) {
			return errors.New("show-alert permission required")
		}
		return nil
	}
	api := map[string]any{"ERROR_BINARY_NOT_FOUND": -1, "ERROR_RUNTIME": -2}
	api["fileInPath"] = bind(func(a []moejs.Value) (any, error) {
		if e := permitted(); e != nil {
			return false, nil
		}
		name := moejs.Arg(a, 0).String()
		if strings.HasPrefix(name, "@") {
			_, e := i.resolvedPath(name)
			return e == nil, nil
		}
		if mobile || strings.ContainsAny(name, `/\`) {
			return false, nil
		}
		_, e := exec.LookPath(name)
		return e == nil, nil
	})
	api["resolvePath"] = bind(func(a []moejs.Value) (any, error) {
		if e := permitted(); e != nil {
			return nil, e
		}
		return i.resolvedPath(moejs.Arg(a, 0).String())
	})
	api["ask"] = bind(func(a []moejs.Value) (any, error) {
		if e := alert(); e != nil {
			return nil, e
		}
		h, e := ui()
		if e != nil {
			return nil, e
		}
		return h.Ask(moejs.Arg(a, 0).String(), "")
	})
	api["prompt"] = bind(func(a []moejs.Value) (any, error) {
		if e := alert(); e != nil {
			return nil, e
		}
		h, e := ui()
		if e != nil {
			return nil, e
		}
		return h.Prompt(moejs.Arg(a, 0).String(), "")
	})
	api["preferredLocalizations"] = bind(func([]moejs.Value) (any, error) {
		h, e := ui()
		if e != nil {
			return nil, e
		}
		return h.PreferredLocalizations(), nil
	})
	api["open"] = bind(func(a []moejs.Value) (any, error) {
		h, e := ui()
		if e != nil {
			return nil, e
		}
		target := moejs.Arg(a, 0).String()
		if !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "http://") {
			target, e = i.resolvedPath(target)
			if e != nil {
				return false, e
			}
		}
		if e = h.OpenExternal(target); e != nil {
			return false, e
		}
		return true, nil
	})
	api["keychainWrite"] = bind(func(a []moejs.Value) (any, error) {
		if len(a) > 2 {
			i.RegisterSecret(a[2].String())
		}
		if i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
			if e := i.checkPermission(PermissionSecrets); e != nil {
				return nil, e
			}
		}
		h, e := ui()
		if e != nil {
			return nil, e
		}
		service, name, secret := moejs.Arg(a, 0).String(), moejs.Arg(a, 1).String(), moejs.Arg(a, 2).String()
		if service == "" {
			return false, nil
		}
		e = h.KeychainWrite(i.opts.Manifest.Identifier+" - "+service+"\x00"+name, secret)
		return e == nil, e
	})
	api["keychainRead"] = bind(func(a []moejs.Value) (any, error) {
		if i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
			if e := i.checkPermission(PermissionSecrets); e != nil {
				return nil, e
			}
		}
		h, e := ui()
		if e != nil {
			return nil, e
		}
		service := moejs.Arg(a, 0).String()
		if service == "" {
			return false, nil
		}
		value, err := h.KeychainRead(i.opts.Manifest.Identifier + " - " + service + "\x00" + moejs.Arg(a, 1).String())
		i.RegisterSecret(value)
		return value, err
	})
	api["chooseFile"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		h, e := ui()
		if e != nil {
			return moejs.Undefined(), e
		}
		opts := map[string]any{"title": moejs.Arg(a, 0).String()}
		if len(a) > 1 {
			v, err := i.rt.ToGo(a[1])
			if err != nil {
				return moejs.Undefined(), err
			}
			if m, ok := v.(map[string]any); ok {
				for k, v := range m {
					opts[k] = v
				}
			}
		}
		p, settle := i.loop.NewPromise()
		i.workers.Add(1)
		go func() {
			defer i.workers.Done()
			result, err := h.ChooseFile(i.ctx, opts)
			settle(func(rt *moejs.Runtime) (moejs.Value, error) {
				if err != nil {
					return moejs.Undefined(), err
				}
				return rt.FromGo(result)
			})
		}()
		return p, nil
	})
	api["exec"] = moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		if mobile {
			return moejs.Undefined(), errors.New("beeplayer.utils.exec is unavailable on mobile")
		}
		if i.opts.Manifest.BeePlayerAPIVersion == BeePlayerAPIVersionV2 {
			if err := i.checkPermission(PermissionExec); err != nil {
				return moejs.Undefined(), err
			}
		} else if e := permitted(); e != nil {
			return moejs.Undefined(), e
		}
		name := moejs.Arg(a, 0).String()
		v, e := i.rt.ToGo(moejs.Arg(a, 1))
		if e != nil {
			return moejs.Undefined(), e
		}
		raw, ok := v.([]any)
		if !ok {
			return moejs.Undefined(), errors.New("exec args must be an array")
		}
		args := make([]string, len(raw))
		for n, x := range raw {
			s, ok := x.(string)
			if !ok {
				return moejs.Undefined(), errors.New("exec args must be strings")
			}
			args[n] = s
		}
		if strings.HasPrefix(name, "@") {
			name, e = i.resolvedPath(name)
		} else if strings.ContainsAny(name, `/\`) {
			return moejs.Undefined(), errors.New("executable must be in PATH or sandbox")
		} else {
			name, e = exec.LookPath(name)
		}
		if e != nil {
			return moejs.Undefined(), e
		}
		cwd := ""
		if len(a) > 2 && !a[2].IsUndefined() && !a[2].IsNull() {
			cwd, e = i.resolvedPath(a[2].String())
			if e != nil {
				return moejs.Undefined(), e
			}
		}
		hooks := []moejs.Value{moejs.Arg(a, 3), moejs.Arg(a, 4)}
		activeHooks := []bool{false, false}
		for n, h := range hooks {
			activeHooks[n] = h.IsObject() && h.AsObject().IsCallable()
		}
		i.execNext++
		id := i.execNext
		i.execHooks[id] = hooks
		p, settle := i.loop.NewPromise()
		i.workers.Add(1)
		go func() {
			defer i.workers.Done()
			cmd := exec.CommandContext(i.ctx, name, args...)
			cmd.WaitDelay = 2 * time.Second
			cmd.Dir = cwd
			makeOutput := func(hook moejs.Value, active bool) *execOutput {
				o := &execOutput{max: 4 << 20}
				if active {
					o.hook = func(s string) {
						i.loop.RunOnLoop(func(rt *moejs.Runtime) {
							if _, e := rt.CallFunction(hook, moejs.Undefined(), moejs.String(s)); e != nil {
								i.log("error", e.Error())
							}
						})
					}
				}
				return o
			}
			stdout, stderr := makeOutput(hooks[0], activeHooks[0]), makeOutput(hooks[1], activeHooks[1])
			cmd.Stdout = stdout
			cmd.Stderr = stderr
			e := cmd.Run()
			status := 0
			if e != nil {
				var exit *exec.ExitError
				if errors.As(e, &exit) {
					status = exit.ExitCode()
				} else {
					settle(func(rt *moejs.Runtime) (moejs.Value, error) { delete(i.execHooks, id); return moejs.Undefined(), e })
					return
				}
			}
			settle(func(rt *moejs.Runtime) (moejs.Value, error) {
				delete(i.execHooks, id)
				return rt.FromGo(map[string]any{"status": status, "stdout": stdout.buf.String(), "stderr": stderr.buf.String()})
			})
		}()
		return p, nil
	})
	return api
}
