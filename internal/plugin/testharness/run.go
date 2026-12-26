// Package testharness runs plugin suites in moejs without a desktop session.
package testharness

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/nexmoe/BeePlayer/internal/plugin"
)

//go:embed runner.js
var runner string

type Options struct {
	Files   []string
	Filter  string
	Timeout time.Duration
}

type Report struct {
	Passed     int                 `json:"passed"`
	Failed     int                 `json:"failed"`
	DurationMs int64               `json:"durationMs"`
	Cases      []Case              `json:"cases"`
	LogErrors  []plugin.DiagRecord `json:"logErrors"`
}

type Case struct {
	Name       string `json:"name"`
	File       string `json:"file"`
	Passed     bool   `json:"passed"`
	DurationMs int64  `json:"durationMs"`
	Error      string `json:"error,omitempty"`
}

func Run(dir string, opts Options) (Report, error) {
	start := time.Now()
	report := Report{Cases: []Case{}, LogErrors: []plugin.DiagRecord{}}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return report, err
	}
	defer root.Close()
	data, err := root.ReadFile("Info.json")
	if err != nil {
		return report, err
	}
	m, err := plugin.ParseManifest(bytes.NewReader(data))
	if err != nil {
		return report, err
	}
	if len(opts.Files) == 0 {
		opts.Files, err = fs.Glob(root.FS(), "tests/*.test.js")
		if err != nil {
			return report, err
		}
	}
	if len(opts.Files) == 0 {
		return report, fmt.Errorf("no tests/*.test.js in %s", dir)
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 5 * time.Second
	}
	for _, name := range opts.Files {
		if filepath.IsAbs(name) {
			abs, e := filepath.Abs(dir)
			if e != nil {
				return report, e
			}
			name, err = filepath.Rel(abs, name)
			if err != nil {
				return report, err
			}
		}
		data, e := root.ReadFile(name)
		if e != nil {
			return report, e
		}
		report.runFile(dir, m, name, string(data), opts)
	}
	report.DurationMs = time.Since(start).Milliseconds()
	return report, nil
}

func (r *Report) runFile(dir string, m plugin.Manifest, file, src string, opt Options) {
	var h *hosts
	var current Case
	started := time.Now()
	finish := func(msg string) {
		if h != nil {
			h.close()
			logs := h.logs.QueryDiag(plugin.DiagFilter{Level: "error"})
			r.LogErrors = append(r.LogErrors, logs...)
			if len(logs) > 0 && msg == "" {
				msg = logs[0].Msg
			}
			h = nil
		}
		if current.Name == "" {
			current.Name = file
		}
		current.File = file
		current.DurationMs = time.Since(started).Milliseconds()
		current.Error = msg
		current.Passed = msg == ""
		if current.Passed {
			r.Passed++
		} else {
			r.Failed++
		}
		r.Cases = append(r.Cases, current)
		current = Case{}
	}
	defer func() {
		if v := recover(); v != nil {
			finish(fmt.Sprint(v))
		}
	}()
	rt := moejs.NewRuntime(moejs.Options{MemoryLimit: 64 << 20})
	loop, err := eventloop.New(rt, eventloop.Options{TaskTimeout: opt.Timeout})
	if err != nil {
		finish(err.Error())
		return
	}
	defer loop.Terminate()
	done := false
	call := func(op string, args []any) (any, error) {
		switch op {
		case "begin":
			name := str(args, 0)
			if !strings.Contains(name, opt.Filter) {
				return false, nil
			}
			started = time.Now()
			current = Case{Name: name}
			h = newHosts(dir, m, opt.Timeout)
			return true, nil
		case "end":
			finish(str(args, 0))
			return nil, nil
		case "done":
			done = true
			return nil, nil
		}
		if h == nil {
			return nil, fmt.Errorf("host operation outside test")
		}
		return h.handle(op, args)
	}
	err = rt.SetGlobal("host", moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		args := []any{}
		for i := 1; i < len(a); i++ {
			v, e := rt.ToGo(a[i])
			if e != nil {
				return moejs.Undefined(), e
			}
			args = append(args, v)
		}
		value, e := call(moejs.Arg(a, 0).String(), args)
		if e != nil {
			return moejs.Undefined(), e
		}
		data, e := json.Marshal(value)
		if e != nil {
			return moejs.Undefined(), e
		}
		return rt.ParseJSON(data)
	}))
	if err != nil {
		finish(err.Error())
		return
	}
	bootstrap, err := moejs.CompileScript("beeplayer:test", runner)
	if err != nil {
		finish(err.Error())
		return
	}
	script, err := moejs.CompileScript(file, "{"+src+"\n}\nrunCases();")
	if err != nil {
		finish(err.Error())
		return
	}
	timer := time.AfterFunc(opt.Timeout, func() { loop.Interrupt(context.DeadlineExceeded) })
	defer timer.Stop()
	err = loop.Run(func(rt *moejs.Runtime) error {
		if _, e := rt.RunScript(bootstrap); e != nil {
			return e
		}
		_, e := rt.RunScript(script)
		return e
	})
	if err != nil {
		finish(err.Error())
	} else if !done || h != nil {
		finish("unsettled test promise")
	}
}

func str(a []any, i int) string {
	if i < len(a) {
		v, _ := a[i].(string)
		return v
	}
	return ""
}

func convert(v, out any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
