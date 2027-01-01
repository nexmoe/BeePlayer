package hls

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

const (
	firstByteLimit = 6 * time.Second
	idleLimit      = 2400 * time.Millisecond
	hedgeDelay     = 1200 * time.Millisecond
)

type download struct {
	cancel   context.CancelFunc
	done     chan struct{}
	start    time.Time
	list     *playlist
	body     *segmentBody
	mu       sync.Mutex
	released bool
	kind     string
	status   int
	oversize bool
	streamed bool
}

// The requester owns the result after done. Speculation can be discarded
// before then, in which case the producer closes the finished body.
func (d *download) setBody(body *segmentBody) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.released {
		body.close()
		return
	}
	d.body = body
}

func (d *download) release() {
	d.cancel()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.released && d.body != nil {
		d.body.close()
	}
	d.released = true
}

type meter struct {
	s        *Session
	source   io.Reader
	watchdog *time.Timer
}

func (m meter) Read(b []byte) (int, error) {
	n, err := m.source.Read(b)
	m.s.input.Add(int64(n))
	if n > 0 && m.watchdog != nil {
		m.watchdog.Reset(idleLimit)
	}
	return n, err
}

func (s *Session) cancelPendingLocked() {
	for u, job := range s.next {
		job.release()
		delete(s.next, u)
	}
}

func (s *Session) cancelExcessPendingLocked(failed *download) {
	var keep *url.URL
	for _, pending := range s.next {
		if pending == failed && s.current != nil && s.cursor+1 < len(s.current.segments) {
			// A speculative failure should not interrupt the next segment
			// on the playback path.
			keep = s.current.segments[s.cursor+1]
			break
		}
	}
	for u, job := range s.next {
		if u == keep && job != failed {
			continue
		}
		select {
		case <-job.done:
			if job.body != nil {
				continue
			}
		default:
		}
		job.release()
		delete(s.next, u)
	}
}

// Entries use the original playlist's URL pointers, so distinct occurrences of
// the same URL, seeks and track changes never share in-flight requests.
func (s *Session) planLocked() {
	p, i := s.current, s.cursor
	if s.ctx.Err() != nil {
		return
	}
	end := min(len(p.segments), i+s.flow.target)
	upcoming := p.segments[i+1 : end]
	for u, job := range s.next {
		keep := false
		for _, next := range upcoming {
			if u == next {
				keep = true
				break
			}
		}
		if !keep {
			job.release()
			delete(s.next, u)
		}
	}
	for off, u := range upcoming {
		if s.next[u] == nil {
			s.next[u] = s.startSegment(s.ctx, s.selectedLocked(p), i+off+1, nil)
		}
	}
}

func (s *Session) window(p *playlist, i int, partial bool) (*download, *playlist, *playlist) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if partial && p.served[i] != nil {
		// Once bytes are visible to the reader, all ranges of this segment
		// must come from that same representation, even across ABR switches.
		return nil, p.served[i], nil
	}
	s.selectLevelLocked(p)
	active := s.selectedLocked(p)
	current := s.next[p.segments[i]]
	delete(s.next, p.segments[i])
	if current != nil {
		active = current.list
	}
	s.current, s.cursor = p, i
	s.planLocked()
	return current, active, s.alternateLocked(p, active)
}

// startup is only used synchronously by the handler for a foreground miss.
// Speculative jobs and mirror races always assemble a complete segment first.
type startup struct {
	writer  http.ResponseWriter
	partial bool
}

func (s *Session) startSegment(parent context.Context, p *playlist, i int, first *startup) *download {
	ctx, cancel := context.WithCancel(parent)
	job := &download{done: make(chan struct{}), cancel: cancel, list: p, start: time.Now()}
	run := func() {
		defer close(job.done)
		defer cancel()
		u := p.segments[i]
		if !s.allowed(u, s.origin) {
			job.status = http.StatusForbidden
			return
		}
		if body := s.cached(p, u); body != nil {
			s.flow.cacheHits.Add(1)
			job.setBody(body)
			return
		}
		if ctx.Err() != nil {
			return
		}
		s.flow.active.Add(1)
		defer s.flow.active.Add(-1)
		start, before := time.Now(), s.input.Load()
		// Give the origin time to send the first body bytes, even when it
		// flushes headers early. Each successful read renews the stall limit.
		timer := time.AfterFunc(firstByteLimit, cancel)
		defer timer.Stop()
		resp, err := s.fetch(ctx, u, http.MethodGet, "")
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if ctx.Err() != nil {
			return
		}
		s.flow.ttfb.Store(max(1, time.Since(start).Milliseconds()))
		if resp.StatusCode != http.StatusOK {
			job.status = resp.StatusCode
			if job.status == http.StatusTooManyRequests || (job.status == http.StatusServiceUnavailable && resp.Header.Get("Retry-After") != "") {
				s.backoff(resp.Header.Get("Retry-After"))
				job.status = http.StatusTooManyRequests
			} else if job.status >= 500 {
				s.serverError(ctx, resp.Header.Get("Retry-After"), job)
			}
			return
		}
		reader := meter{s, resp.Body, timer}
		if first != nil && resp.ContentLength > 64<<10 {
			if first.stream(parent, job, i, reader, resp) {
				s.measured(start, before)
			}
			return
		}
		if resp.ContentLength > maxSegment {
			job.oversize = true
			return
		}
		var buffer segmentBuffer
		n, err := io.Copy(&buffer, io.LimitReader(reader, maxSegment+1))
		timer.Stop()
		if n > maxSegment || buffer.err != nil {
			// Fall back to a direct relay if the scratch volume cannot accept
			// the segment. A local storage failure isn't an origin failure.
			job.oversize = true
		}
		if job.oversize || err != nil || ctx.Err() != nil || n == 0 {
			buffer.close()
			return
		}
		s.measured(start, before)
		job.kind = resp.Header.Get("Content-Type")
		s.storeCached(p, u, resp, &buffer.segmentBody)
		job.setBody(&buffer.segmentBody)
	}
	if first != nil {
		run()
	} else {
		go run()
	}
	return job
}

// stream overlaps decoding with transfer of a large first segment. Hold only
// a small prefix until the connection proves viable. Hash the bytes delivered
// to the decoder to validate any retry without storing a second copy.
func (first *startup) stream(ctx context.Context, job *download, i int, reader meter, resp *http.Response) bool {
	prefix := make([]byte, 32<<10)
	if _, err := io.ReadFull(reader, prefix); err != nil {
		return false
	}
	s, p := reader.s, job.list
	job.streamed = true
	hash := sha256.New()
	retryable := resp.ContentLength <= maxSegment
	if retryable {
		_, _ = hash.Write(prefix)
	}
	var capture segmentBuffer
	defer capture.close()
	key, expires := s.cacheTarget(p, p.segments[i], resp)
	if retryable && expires > 0 {
		_, _ = capture.Write(prefix)
		reader.source = io.TeeReader(reader.source, bestEffortCapture{&capture})
	}
	w := first.writer
	if kind := resp.Header.Get("Content-Type"); kind != "" {
		w.Header().Set("Content-Type", kind)
	}
	size := strconv.FormatInt(resp.ContentLength, 10)
	w.Header().Set("Content-Length", size)
	w.Header().Set("Accept-Ranges", "bytes")
	if first.partial {
		w.Header().Set("Content-Range", "bytes 0-"+strconv.FormatInt(resp.ContentLength-1, 10)+"/"+size)
		w.WriteHeader(http.StatusPartialContent)
	}
	if _, err := w.Write(prefix); err != nil {
		return false
	}
	var dst io.Writer = w
	if retryable {
		dst = io.MultiWriter(w, hash)
	}
	n, err := io.Copy(dst, reader)
	reader.watchdog.Stop()
	sent := int64(len(prefix)) + n
	if err != nil || sent != resp.ContentLength {
		if ctx.Err() != nil || !retryable || sent >= resp.ContentLength {
			return false
		}
		// Bytes were already delivered. Never change origin or encoding here.
		// Verify the entire prefix before handing the decoder the remaining bytes.
		s.flow.retries.Add(1)
		retry := s.startSegment(ctx, p, i, nil)
		defer retry.release()
		select {
		case <-ctx.Done():
			return false
		case <-retry.done:
			if retry.body == nil || retry.body.size != resp.ContentLength {
				return false
			}
			body := retry.body.reader()
			prefixHash := sha256.New()
			if n, err := io.CopyN(prefixHash, body, sent); err != nil || n != sent || !bytes.Equal(hash.Sum(nil), prefixHash.Sum(nil)) {
				return false
			}
			if _, err := io.Copy(w, body); err == nil {
				s.delivered(p, i, resp.ContentLength)
			}
			return false
		}
	}
	s.delivered(p, i, resp.ContentLength)
	if capture.err == nil && capture.size == sent && expires > 0 {
		s.opts.Cache.put(key, &capture.segmentBody, expires)
	}
	return true
}

func retryableStatus(status int) bool {
	return status == 0 || status == http.StatusRequestTimeout || status >= 500
}

// Race a verified equivalent rendition when the current one is late. With no
// mirror, retry transient server or transport errors with brief stepped
// backoff so concurrency-limiting origins can recover. Nothing is emitted
// until a whole body is ready.
func (s *Session) recoverSegment(ctx context.Context, job *download, alt *playlist, i int) (result *download) {
	defer func() {
		if job != result {
			job.release()
		}
	}()
	// Prefer a completed prefetch, including when it is older than the hedge delay.
	var hedge <-chan time.Time
	if alt != nil {
		select {
		case <-job.done:
		default:
			hedge = time.After(time.Until(job.start.Add(hedgeDelay)))
		}
	}
	primary := job.done
	select {
	case <-ctx.Done():
		return nil
	case <-primary:
		if job.body != nil || job.oversize || job.status == http.StatusTooManyRequests {
			return job
		}
		if alt == nil {
			if !retryableStatus(job.status) {
				return job
			}
			return s.retrySingleOrigin(ctx, job, i)
		}
		primary = nil
	case <-hedge:
		// Reserve bandwidth for both contenders instead of starting more
		// distant downloads while a frame is blocked.
	}
	if time.Since(job.start) >= hedgeDelay {
		s.backoff("1")
	}
	s.flow.retries.Add(1)
	backup := s.startSegment(ctx, alt, i, nil)
	defer func() {
		if backup != result {
			backup.release()
		}
	}()
	other := backup.done
	for primary != nil || other != nil {
		select {
		case <-ctx.Done():
			return nil
		case <-primary:
			if job.body != nil {
				return job
			}
			primary = nil
		case <-other:
			if backup.body != nil {
				return backup
			}
			other = nil
		}
	}
	return backup
}

func (s *Session) retrySingleOrigin(ctx context.Context, last *download, i int) *download {
	delays := [...]time.Duration{150 * time.Millisecond, 350 * time.Millisecond, 700 * time.Millisecond}
	for attempt, delay := range delays {
		// Transport drops or stale failed prefetches retry immediately on the
		// first attempt; fresh 5xx responses wait briefly so canceled
		// speculative requests can finish draining.
		if attempt == 0 && (last.status < 500 || time.Since(last.start) >= delay) {
			delay = 0
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				last.release()
				return nil
			case <-timer.C:
			}
		}
		s.flow.retries.Add(1)
		retry := s.startSegment(ctx, last.list, i, nil)
		last.release()
		select {
		case <-ctx.Done():
			retry.release()
			return nil
		case <-retry.done:
		}
		last = retry
		if last.body != nil || last.oversize || last.status == http.StatusTooManyRequests || !retryableStatus(last.status) {
			return last
		}
	}
	return last
}

func (s *Session) servePreviewSegment(w http.ResponseWriter, r *http.Request, p *playlist, i int) {
	// Use the advertised rendition throughout the preview seek without
	// moving the playback cursor or scheduling prefetches.
	u := p.segments[i]
	if body := s.cached(p, u); body != nil {
		defer body.close()
		http.ServeContent(w, r, r.URL.Path, time.Time{}, body.reader())
		return
	}
	s.relay(w, r, u)
}

func (s *Session) serveSegment(w http.ResponseWriter, r *http.Request, p *playlist, i int) {
	if s.opts.DisablePrefetch {
		s.relay(w, r, p.segments[i])
		return
	}
	if r.Method != http.MethodGet {
		s.mu.Lock()
		chosen := p.served[i]
		if chosen == nil {
			chosen = s.selectedLocked(p)
		}
		s.mu.Unlock()
		s.relay(w, r, chosen.segments[i])
		return
	}
	span := r.Header.Get("Range")
	partial := span != "" && span != "bytes=0-"
	job, active, alt := s.window(p, i, partial)
	if job == nil {
		var first *startup
		if alt == nil && !partial && len(p.ladder) == 0 {
			first = &startup{writer: w, partial: span != ""}
		}
		job = s.startSegment(r.Context(), active, i, first)
		if first != nil && job.streamed {
			job.release()
			return
		}
	}
	got := s.recoverSegment(r.Context(), job, alt, i)
	if got == nil {
		return
	}
	defer got.release()
	if len(p.ladder) > 0 && (got.oversize || got.body != nil) {
		s.mu.Lock()
		if p.served == nil {
			p.served = make(map[int]*playlist)
		}
		p.served[i] = got.list
		s.mu.Unlock()
	}
	if got.body == nil {
		if got.oversize {
			// Oversized bodies bypass both the memory queue and disk cache.
			s.relay(w, r, got.list.segments[i])
			return
		}
		code := got.status
		if code < 400 {
			code = http.StatusBadGateway
		}
		w.WriteHeader(code)
		return
	}
	if span == "" || span == "bytes=0-" {
		s.delivered(got.list, i, got.body.size)
	}
	if got.kind != "" {
		w.Header().Set("Content-Type", got.kind)
	}
	http.ServeContent(w, r, r.URL.Path, time.Time{}, got.body.reader())
}

func (s *Session) relay(w http.ResponseWriter, r *http.Request, u *url.URL) {
	resp, err := s.fetch(r.Context(), u, r.Method, r.Header.Get("Range"))
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		w.WriteHeader(resp.StatusCode)
		return
	}
	for _, name := range []string{"Accept-Ranges", "Content-Type", "Content-Length", "Content-Range"} {
		if value := resp.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, meter{s, resp.Body, nil})
}
