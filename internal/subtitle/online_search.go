package subtitle

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	SourceSearching     = "searching"
	SourceAvailable     = "available"
	SourceNotConfigured = "not_configured"
	SourceUnauthorized  = "unauthorized"
	SourceLimited       = "limited"
	SourceUnavailable   = "unavailable"
	SourceDisabled      = "disabled"
	SourceUnsupported   = "unsupported"
	SourceTimedOut      = "timed_out"
)

var (
	ErrSourceNotConfigured = errors.New("subtitle source needs configuration")
	ErrSourceUnsupported   = errors.New("subtitle source cannot search this media")
)

type SourceStatus struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	Count int    `json:"count"`
}

type SearchResult struct {
	Query              SearchRequest  `json:"query"`
	Candidates         []Candidate    `json:"candidates"`
	Sources            []SourceStatus `json:"sources"`
	Complete           bool           `json:"complete"`
	PlaybackGeneration uint64         `json:"playbackGeneration,omitempty"`
	SourceRevision     uint64         `json:"sourceRevision,omitempty"`
}

type AppliedSubtitle struct {
	Handle   string `json:"id"`
	Path     string `json:"-"`
	Language string `json:"language,omitempty"`
	TrackID  int    `json:"trackId"`
	Slot     string `json:"slot"`
}

// Clone returns a search snapshot detached from the coordinator and its handles.
func (result SearchResult) Clone() SearchResult {
	result.Query.Languages = slices.Clone(result.Query.Languages)
	result.Query.SourceIDs = slices.Clone(result.Query.SourceIDs)
	result.Query.Aliases = slices.Clone(result.Query.Aliases)
	result.Sources = slices.Clone(result.Sources)
	result.Candidates = slices.Clone(result.Candidates)
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		candidate.Evidence = slices.Clone(candidate.Evidence)
		candidate.Languages = slices.Clone(candidate.Languages)
		candidate.Files = slices.Clone(candidate.Files)
	}
	return result
}

const (
	providerTimeout       = 12 * time.Second
	maxProviderCandidates = 100
)

type providerSearchLimit struct {
	gate     chan struct{}
	retryAt  time.Time
	revision uint64
}

// searchLimits keeps all players and assistant sessions on the same provider
// budget. A provider that times out still owns its gate until its call returns.
type searchLimits struct {
	mu          sync.Mutex
	global      chan struct{}
	perProvider map[string]*providerSearchLimit
}

func (l *searchLimits) provider(id string, revision uint64) (chan struct{}, *providerSearchLimit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.global == nil {
		l.global = make(chan struct{}, 4)
		l.perProvider = make(map[string]*providerSearchLimit)
	}
	source := l.perProvider[id]
	if source == nil || source.revision != revision {
		source = &providerSearchLimit{gate: make(chan struct{}, 1), revision: revision}
		l.perProvider[id] = source
	}
	return l.global, source
}

type sourceSearchResult struct {
	index      int
	status     SourceStatus
	candidates []Candidate
}

// SearchOnline searches enabled providers concurrently and emits a complete
// snapshot whenever a source finishes. Provider errors are represented by safe,
// machine-readable statuses since their messages may contain request secrets.
func (r *Registry) SearchOnline(ctx context.Context, query SearchRequest, ids []string,
	prepare func(context.Context, Provider) error, update func(SearchResult),
) (SearchResult, error) {
	result := SearchResult{Query: query, Sources: []SourceStatus{}, Candidates: []Candidate{}}
	ids = slices.Compact(slices.Clone(ids))
	seen := make(map[string]bool, len(ids))
	responses := make(chan sourceSearchResult, len(ids))
	pending := 0
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		provider, revision := r.Versioned(id)
		status := SourceStatus{ID: id, Name: id, State: SourceUnavailable}
		index := len(result.Sources)
		if provider == nil {
			result.Sources = append(result.Sources, status)
			continue
		}
		status.Name, status.State = provider.Name(), SourceSearching
		result.Sources = append(result.Sources, status)
		pending++
		go func() {
			responses <- r.searchSource(ctx, query, index, status, provider, revision, prepare)
		}()
	}
	result.Complete = pending == 0
	if update != nil {
		update(result.Clone())
	}
	var candidates []Candidate
	for pending > 0 {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case response := <-responses:
			pending--
			result.Sources[response.index] = response.status
			candidates = append(candidates, response.candidates...)
			result.Complete = pending == 0
			result.Candidates = RankOnlineCandidates(query, candidates, result.Complete)
			if update != nil {
				update(result.Clone())
			}
		}
	}
	return result, ctx.Err()
}

func (r *Registry) searchSource(ctx context.Context, query SearchRequest, index int, status SourceStatus,
	provider Provider, revision uint64, prepare func(context.Context, Provider) error,
) sourceSearchResult {
	result := sourceSearchResult{index: index, status: status}
	hasFingerprint := status.ID == ShooterID || status.ID == OpenSubID
	if extension, ok := provider.(PluginProvider); ok && extension.Fingerprint != "" {
		hasFingerprint = true
	}
	local := localMediaPath(query.MediaPath) != ""
	if (query.Query == "" && query.Title == "" && (!local || !hasFingerprint)) || (status.ID == ShooterID && !local) {
		result.status.State = SourceUnsupported
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	global, budget := r.search.provider(status.ID, revision)
	finished := make(chan sourceSearchResult, 1)
	go func(initial sourceSearchResult) {
		finished <- r.callSearchSource(ctx, initial, query, provider, revision, prepare, global, budget)
	}(result)
	select {
	case <-ctx.Done():
		result.status.State = SourceTimedOut
		return result
	case final := <-finished:
		return final
	}
}

func (r *Registry) callSearchSource(ctx context.Context, result sourceSearchResult, query SearchRequest, provider Provider,
	revision uint64, prepare func(context.Context, Provider) error, global chan struct{}, budget *providerSearchLimit,
) sourceSearchResult {
	status := &result.status
	select {
	case budget.gate <- struct{}{}:
		defer func() { <-budget.gate }()
	case <-ctx.Done():
		status.State = SourceTimedOut
		return result
	}
	r.search.mu.Lock()
	coolingDown := time.Now().Before(budget.retryAt)
	r.search.mu.Unlock()
	if coolingDown {
		status.State = SourceLimited
		return result
	}
	select {
	case global <- struct{}{}:
		defer func() { <-global }()
	case <-ctx.Done():
		status.State = SourceTimedOut
		return result
	}
	if _, active := r.Versioned(status.ID); active != revision {
		status.State = SourceDisabled
		return result
	}
	if prepare != nil {
		if err := prepare(ctx, provider); err != nil {
			status.State = sourceFailure(err)
			return result
		}
	}
	found, err := provider.Search(ctx, query)
	if (err == nil || (status.ID == SubVaultID && errors.Is(err, ErrSourceUnsupported))) &&
		query.Query == "" && len(query.Aliases) > 0 && status.ID != ShooterID && ctx.Err() == nil &&
		!slices.ContainsFunc(found, func(candidate Candidate) bool {
			ranked, compatible := compatibleOnlineCandidate(query, candidate)
			return compatible && ranked.candidate.Confidence != ConfidenceConflict &&
				(slices.Contains(ranked.candidate.Evidence, "title") || slices.Contains(ranked.candidate.Evidence, "fingerprint"))
		}) {
		alternative := query
		alternative.Title = query.Aliases[0]
		matches, alternateErr := provider.Search(ctx, alternative)
		if alternateErr == nil {
			found, err = append(matches, found...), nil
		} else if len(found) == 0 {
			err = alternateErr
		}
	}
	if err != nil {
		status.State = sourceFailure(err)
		var failure *HTTPError
		if errors.As(err, &failure) && status.State == SourceLimited {
			r.search.mu.Lock()
			budget.retryAt = time.Now().Add(max(10*time.Second, failure.RetryAfter))
			r.search.mu.Unlock()
		}
		return result
	}
	if _, active := r.Versioned(status.ID); active != revision {
		status.State = SourceDisabled
		return result
	}
	found = found[:min(len(found), maxProviderCandidates)]
	for i := range found {
		found[i].ProviderID, found[i].ProviderName = status.ID, status.Name
		found[i].Registration = revision
	}
	status.State, status.Count = SourceAvailable, len(found)
	result.candidates = found
	return result
}

func sourceFailure(err error) string {
	var failure *HTTPError
	var netErr net.Error
	switch {
	case errors.Is(err, ErrSourceNotConfigured):
		return SourceNotConfigured
	case errors.Is(err, ErrSourceUnsupported), errors.Is(err, ErrMediaTooSmall):
		return SourceUnsupported
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return SourceTimedOut
	case errors.As(err, &failure):
		switch failure.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return SourceUnauthorized
		case http.StatusTooManyRequests:
			return SourceLimited
		}
	}
	return SourceUnavailable
}
