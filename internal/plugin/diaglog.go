package plugin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

const (
	ERR_MANIFEST_INVALID    = "ERR_MANIFEST_INVALID"
	ERR_PERMISSION_MISSING  = "ERR_PERMISSION_MISSING"
	ERR_DOMAIN_NOT_ALLOWED  = "ERR_DOMAIN_NOT_ALLOWED"
	ERR_SLOT_UNKNOWN        = "ERR_SLOT_UNKNOWN"
	ERR_SLOT_PROTECTED      = "ERR_SLOT_PROTECTED"
	ERR_SLOT_CONFLICT       = "ERR_SLOT_CONFLICT"
	ERR_SDUI_SCHEMA         = "ERR_SDUI_SCHEMA"
	ERR_WEBVIEW_CSP         = "ERR_WEBVIEW_CSP"
	ERR_RUNTIME_TIMEOUT     = "ERR_RUNTIME_TIMEOUT"
	ERR_IINA_INCOMPAT       = "ERR_IINA_INCOMPAT"
	WARN_SLOW_INPUT_HANDLER = "WARN_SLOW_INPUT_HANDLER"
	LOG_RATE_LIMITED        = "LOG_RATE_LIMITED"
)

var hints = map[string]string{
	ERR_MANIFEST_INVALID:    "Check the indicated Info.json field and reload.",
	ERR_PERMISSION_MISSING:  "Declare the required permission in Info.json and request approval.",
	ERR_DOMAIN_NOT_ALLOWED:  "Check the target and redirect hosts against allowedDomains.",
	ERR_SLOT_UNKNOWN:        "Check the slot and anchor names in the slot catalog.",
	ERR_SLOT_PROTECTED:      "Keep system controls and plugin settings accessible. Use an adjacent insertion slot.",
	ERR_SLOT_CONFLICT:       "Select the active replacement in Settings → Plugins.",
	ERR_SDUI_SCHEMA:         "Check node type and props. Use a virtual list above 2,000 nodes.",
	ERR_WEBVIEW_CSP:         "Load scripts from the plugin bundle and use the network bridge for requests.",
	ERR_RUNTIME_TIMEOUT:     "Split long synchronous work into smaller asynchronous tasks.",
	ERR_IINA_INCOMPAT:       `Guard BeePlayer APIs with typeof beeplayer !== "undefined".`,
	WARN_SLOW_INPUT_HANDLER: "Return from input handlers within 50 ms.",
	LOG_RATE_LIMITED:        "Reduce duplicate messages or aggregate counters.",
}

func Hint(code string) string { return hints[code] }
func NewTraceID() string      { var b [12]byte; rand.Read(b[:]); return "tr_" + hex.EncodeToString(b[:]) }

type DiagRecord struct {
	TS            time.Time      `json:"ts"`
	Seq           uint64         `json:"seq"`
	Level         string         `json:"level"`
	PluginID      string         `json:"pluginId"`
	PluginVersion string         `json:"pluginVersion"`
	Instance      string         `json:"instance"`
	Source        string         `json:"source"`
	TraceID       string         `json:"traceId,omitempty"`
	Code          string         `json:"code,omitempty"`
	Msg           string         `json:"msg"`
	File          string         `json:"file,omitempty"`
	Line          int            `json:"line,omitempty"`
	Col           int            `json:"col,omitempty"`
	Stack         string         `json:"stack,omitempty"`
	DurationMs    float64        `json:"durationMs,omitempty"`
	Fields        map[string]any `json:"fields,omitempty"`
	Hint          string         `json:"hint,omitempty"`
}

type DiagFilter struct {
	PluginID, Instance, Source, TraceID, Code, Level, MinLevel, Contains string
	Since                                                                time.Time
	AfterSeq                                                             uint64
	Limit                                                                int
}

var severity = map[string]int{"trace": 0, "debug": 1, "info": 2, "warn": 3, "error": 4}

func (f DiagFilter) matches(r DiagRecord) bool {
	return (f.PluginID == "" || r.PluginID == f.PluginID) && (f.Instance == "" || r.Instance == f.Instance) &&
		(f.Source == "" || r.Source == f.Source) && (f.TraceID == "" || r.TraceID == f.TraceID) && (f.Code == "" || r.Code == f.Code) &&
		(f.Level == "" || r.Level == f.Level) && severity[r.Level] >= severity[f.MinLevel] &&
		!r.TS.Before(f.Since) && r.Seq > f.AfterSeq && strings.Contains(r.Msg, f.Contains)
}

const (
	redacted    = "[REDACTED]"
	ringSize    = 2000
	diagMaxSize = 5 << 20
)

var sensitiveKey = regexp.MustCompile(`(?i)^(authorization|cookie|set-cookie|x-api-key|token|api_key|apikey|secret|password|access_token)$`)
var headerValue = regexp.MustCompile(`(?i)(\b(?:authorization|cookie|set-cookie|x-api-key)["']?\s*[:=]\s*)[^\r\n]*`)
var queryValue = regexp.MustCompile(`(?i)(\b(?:access_token|token|api_key|apikey|secret|password)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^&\s#,}]+)`)

type rateKey struct{ source, code, msg string }
type rateCounter struct {
	start   time.Time
	count   int
	summary uint64
	index   int
}

type diagStream struct {
	ring    []DiagRecord
	next    int
	rates   map[rateKey]*rateCounter
	secrets []string
}

type DiagLog struct {
	mu          sync.Mutex
	dir         string
	streams     map[string]*diagStream
	seq, next   uint64
	subscribers map[uint64]func(DiagRecord)
	diskErr     error
}

func NewDiagLog(dir string) *DiagLog {
	return &DiagLog{dir: dir, streams: map[string]*diagStream{}, subscribers: map[uint64]func(DiagRecord){}}
}

func (d *DiagLog) stream(id string) *diagStream {
	s := d.streams[id]
	if s == nil {
		s = &diagStream{rates: map[rateKey]*rateCounter{}}
		d.streams[id] = s
	}
	return s
}

func (d *DiagLog) RegisterSecret(id, value string) {
	if value == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.stream(id)
	for _, v := range s.secrets {
		if v == value {
			return
		}
	}
	s.secrets = append(s.secrets, value)
	sort.Slice(s.secrets, func(i, j int) bool { return len(s.secrets[i]) > len(s.secrets[j]) })
}

func (s *diagStream) clean(v string) string {
	if v == "" {
		return ""
	}
	for _, secret := range s.secrets {
		v = strings.ReplaceAll(v, secret, redacted)
	}
	if !strings.ContainsAny(v, "=:") {
		return v
	}
	v = headerValue.ReplaceAllString(v, "${1}"+redacted)
	return queryValue.ReplaceAllString(v, "${1}"+redacted)
}

func (s *diagStream) scrub(v any) any {
	switch a := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(a))
		for k, x := range a {
			if sensitiveKey.MatchString(k) {
				out[s.clean(k)] = redacted
			} else {
				out[s.clean(k)] = s.scrub(x)
			}
		}
		return out
	case []any:
		for n, x := range a {
			a[n] = s.scrub(x)
		}
	case string:
		return s.clean(a)
	}
	return v
}

func copyFields(v map[string]any) map[string]any {
	if v == nil {
		return nil
	}
	b, e := json.Marshal(v)
	if e != nil {
		return nil
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func (r DiagRecord) clone() DiagRecord { r.Fields = copyFields(r.Fields); return r }

func (d *DiagLog) Record(r DiagRecord) (DiagRecord, bool) {
	now := time.Now()
	if r.TraceID == "" {
		r.TraceID = NewTraceID()
	}
	if r.Hint == "" {
		r.Hint = Hint(r.Code)
	}
	if r.Level == "" || r.Level == "log" {
		r.Level = "info"
	}
	r.Fields = copyFields(r.Fields)
	d.mu.Lock()
	s := d.stream(r.PluginID)
	for _, v := range []*string{&r.Msg, &r.Stack, &r.File, &r.Hint, &r.Instance, &r.Source, &r.TraceID, &r.Code, &r.PluginVersion, &r.Level} {
		*v = s.clean(*v)
	}
	if r.Fields != nil {
		r.Fields = s.scrub(r.Fields).(map[string]any)
	}
	if len(r.Msg) > 16384 {
		r.Msg = r.Msg[:16384] + "…"
	}
	key := rateKey{r.Source, r.Code, r.Msg}
	counter := s.rates[key]
	if counter == nil || now.Sub(counter.start) >= time.Minute {
		if len(s.rates) >= 4096 {
			for k, c := range s.rates {
				if now.Sub(c.start) >= time.Minute || c.count == 1 {
					delete(s.rates, k)
				}
			}
			if len(s.rates) >= 4096 {
				clear(s.rates)
			}
		}
		counter = &rateCounter{start: now}
		s.rates[key] = counter
	}
	counter.count++
	if counter.count > 600 {
		if counter.summary != 0 {
			idx := counter.index
			if idx < len(s.ring) && s.ring[idx].Seq == counter.summary {
				s.ring[idx].Fields["suppressed"] = counter.count - 600
			}
			d.mu.Unlock()
			return DiagRecord{}, false
		}
		counter.summary = d.seq + 1
		counter.index = s.next
		r.Level = "warn"
		r.Code = LOG_RATE_LIMITED
		r.Hint = Hint(r.Code)
		r.Fields = map[string]any{"suppressed": 1, "limit": 600}
		r.Msg = "Duplicate log messages suppressed for this minute"
	}
	d.seq++
	r.Seq = d.seq
	r.TS = now
	if len(s.ring) < ringSize {
		s.ring = append(s.ring, r)
	} else {
		s.ring[s.next] = r
	}
	s.next = (s.next + 1) % ringSize
	if d.dir != "" && identifierPattern.MatchString(r.PluginID) {
		if err := d.write(r); err != nil {
			d.diskErr = err
		}
	}
	var subs []func(DiagRecord)
	for _, fn := range d.subscribers {
		subs = append(subs, fn)
	}
	r = r.clone()
	d.mu.Unlock()
	for _, fn := range subs {
		fn(r.clone())
	}
	return r, true
}

func (d *DiagLog) Err() error { d.mu.Lock(); defer d.mu.Unlock(); return d.diskErr }
func (d *DiagLog) write(r DiagRecord) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data) >= diagMaxSize {
		return fmt.Errorf("diagnostic exceeds file size limit")
	}
	if err = os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	name := filepath.Join(d.dir, r.PluginID+".jsonl")
	st, err := os.Lstat(name)
	if err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("unsafe diagnostic file")
		}
		if st.Size()+int64(len(data))+1 > diagMaxSize {
			if err = os.Rename(name+".1", name+".2"); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err = os.Rename(name, name+".1"); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(data, '\n'))
	ce := f.Close()
	if err != nil {
		return err
	}
	return ce
}

func (d *DiagLog) QueryDiag(f DiagFilter) []DiagRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []DiagRecord
	for id, s := range d.streams {
		if f.PluginID != "" && id != f.PluginID {
			continue
		}
		for _, r := range s.ring {
			if f.matches(r) {
				out = append(out, r.clone())
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}

func (d *DiagLog) SubscribeDiag(fn func(DiagRecord)) func() {
	if fn == nil {
		return func() {}
	}
	d.mu.Lock()
	d.next++
	id := d.next
	d.subscribers[id] = fn
	d.mu.Unlock()
	return func() { d.mu.Lock(); delete(d.subscribers, id); d.mu.Unlock() }
}

func (d *DiagLog) IngestWebViewLog(pluginID, instance string, r DiagRecord) {
	r.PluginID = pluginID
	r.Instance = instance
	if !strings.HasPrefix(r.Source, "webview.") {
		r.Source = "webview.console"
	}
	d.Record(r)
}

func (i *PluginInstance) RegisterSecret(secret string) {
	i.opts.Diag.RegisterSecret(i.opts.Manifest.Identifier, secret)
}

func (i *PluginInstance) QueryDiag(f DiagFilter) []DiagRecord {
	f.PluginID = i.opts.Manifest.Identifier
	return i.opts.Diag.QueryDiag(f)
}

func (i *PluginInstance) SubscribeDiag(fn func(DiagRecord)) func() {
	return i.opts.Diag.SubscribeDiag(func(r DiagRecord) {
		if r.PluginID == i.opts.Manifest.Identifier && fn != nil {
			fn(r)
		}
	})
}

func (i *PluginInstance) diagnose(r DiagRecord) (DiagRecord, bool) {
	r.PluginID = i.opts.Manifest.Identifier
	r.PluginVersion = i.opts.Manifest.Version
	r.Instance = i.opts.Label
	if r.Instance == "" {
		r.Instance = "global"
	}
	if t := i.traceID.Load(); t != nil && r.TraceID == "" {
		r.TraceID = *t
	}
	return i.opts.Diag.Record(r)
}

func (i *PluginInstance) runtimeError(err error) {
	if errors.Is(err, eventloop.ErrTerminated) {
		return
	}
	record := DiagRecord{Level: "error", Source: "js.exception", Msg: err.Error()}
	if errors.Is(err, eventloop.ErrTaskTimeout) {
		record.Code = ERR_RUNTIME_TIMEOUT
	}
	if record.Code == ERR_RUNTIME_TIMEOUT || errors.Is(err, moejs.ErrMemoryLimit) {
		i.fatalOnce.Do(func() { i.diagnose(record) })
		return
	}
	i.diagnose(record)
}
