// Adapted from github.com/yetone/alma/server-go/internal/mcpclient, mcpservers and mcpoauth.
// Copyright (c) 2025-2026 yetone. MIT License (see ../../ai/LICENSE).

package mcp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// TokenProvider returns a resource-scoped bearer credential. forceRefresh
// requests one refresh after a protected endpoint rejects the current token.
type TokenProvider interface {
	AccessToken(ctx context.Context, resource string, forceRefresh bool) (string, error)
}
type Token struct {
	AccessToken, RefreshToken, Endpoint string
	ExpiresAt                           time.Time
}

// TokenStore must be backed by secure storage, e.g. mygo.Secrets. The
// storage key includes the resource and public client ID.
type TokenStore interface {
	Load(context.Context, string) (Token, error)
	Save(context.Context, string, Token) error
}

type OAuthClient struct {
	ClientID string
	Store    TokenStore
	HTTP     *http.Client
	mu       sync.Mutex
}

type metadata struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	PKCE          []string `json:"code_challenge_methods_supported"`
}

type Authorization struct {
	URL                                           string
	resource, redirect, endpoint, verifier, state string
	used                                          bool
}

func secureURL(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e == nil && u.Hostname() != "" && u.User == nil && u.Fragment == "" {
		if u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()) {
			return u, nil
		}
	}
	return nil, errors.New("OAuth requires HTTPS or loopback")
}

func (o *OAuthClient) fetch(ctx context.Context, endpoint string, form url.Values, out any) error {
	if _, err := secureURL(endpoint); err != nil {
		return err
	}
	method := "GET"
	var body io.Reader
	if form != nil {
		method = "POST"
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("invalid OAuth endpoint")
	}
	req.Header.Set("Accept", "application/json")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := noRedirects(o.HTTP).Do(req)
	if err != nil {
		return errors.New("OAuth endpoint unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out) != nil {
		return errors.New("OAuth exchange or metadata request failed")
	}
	return nil
}

func (o *OAuthClient) discover(ctx context.Context, resource string) (metadata, error) {
	u, err := secureURL(resource)
	if err != nil {
		return metadata{}, err
	}
	origin := u.Scheme + "://" + u.Host
	issuer := origin
	for _, path := range slices.Compact([]string{strings.TrimSuffix(u.EscapedPath(), "/"), ""}) {
		var protected struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
		}
		if o.fetch(ctx, origin+"/.well-known/oauth-protected-resource"+path, nil, &protected) != nil {
			continue
		}
		if protected.Resource != "" && protected.Resource != resource {
			return metadata{}, errors.New("OAuth resource mismatch")
		}
		if len(protected.Servers) > 0 {
			issuer = protected.Servers[0]
		}
		break
	}
	auth, err := secureURL(issuer)
	if err != nil {
		return metadata{}, err
	}
	base := auth.Scheme + "://" + auth.Host
	path := strings.TrimSuffix(auth.EscapedPath(), "/")
	for _, endpoint := range []string{base + "/.well-known/oauth-authorization-server" + path, base + "/.well-known/openid-configuration" + path, base + path + "/.well-known/openid-configuration"} {
		var m metadata
		if o.fetch(ctx, endpoint, nil, &m) != nil {
			continue
		}
		if m.Issuer != issuer || m.PKCE != nil && !slices.Contains(m.PKCE, "S256") {
			return metadata{}, errors.New("invalid issuer or unsupported PKCE method")
		}
		if _, err = secureURL(m.Authorization); err != nil {
			return metadata{}, err
		}
		if _, err = secureURL(m.Token); err != nil {
			return metadata{}, err
		}
		return m, nil
	}
	return metadata{}, errors.New("OAuth metadata unavailable")
}

// Begin returns the browser URL. The UI owns browser launch and callback
// routing. Keep this one-time authorization in memory until Exchange.
func (o *OAuthClient) Begin(ctx context.Context, resource, redirect, scope string) (*Authorization, error) {
	if o.Store == nil || o.ClientID == "" {
		return nil, errors.New("missing OAuth client or token store")
	}
	if _, err := secureURL(redirect); err != nil {
		return nil, err
	}
	m, err := o.discover(ctx, resource)
	if err != nil {
		return nil, err
	}
	var random [32]byte
	rand.Read(random[:])
	a := &Authorization{resource: resource, redirect: redirect, endpoint: m.Token, state: rand.Text(), verifier: base64.RawURLEncoding.EncodeToString(random[:])}
	digest := sha256.Sum256([]byte(a.verifier))
	u, _ := url.Parse(m.Authorization)
	q := u.Query()
	q.Set("client_id", o.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("state", a.state)
	q.Set("resource", resource)
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(digest[:]))
	if scope != "" {
		q.Set("scope", scope)
	}
	u.RawQuery = q.Encode()
	a.URL = u.String()
	return a, nil
}

func (o *OAuthClient) Exchange(ctx context.Context, a *Authorization, code, state string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if a == nil || a.used || state == "" || state != a.state || code == "" {
		return errors.New("invalid OAuth callback")
	}
	a.used = true
	_, err := o.grant(ctx, a.resource, Token{Endpoint: a.endpoint}, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {a.redirect}, "code_verifier": {a.verifier},
	})
	return err
}

func (o *OAuthClient) key(resource string) string { return o.ClientID + "|" + resource }

func (o *OAuthClient) grant(ctx context.Context, resource string, token Token, form url.Values) (string, error) {
	form.Set("client_id", o.ClientID)
	form.Set("resource", resource)
	var result struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
	}
	if err := o.fetch(ctx, token.Endpoint, form, &result); err != nil {
		return "", err
	}
	if result.Access == "" {
		return "", errors.New("missing access token")
	}
	token.AccessToken = result.Access
	if result.Refresh != "" {
		token.RefreshToken = result.Refresh
	}
	token.ExpiresAt = time.Time{}
	if result.Expires > 0 {
		token.ExpiresAt = time.Now().Add(time.Duration(result.Expires) * time.Second)
	}
	if o.Store.Save(ctx, o.key(resource), token) != nil {
		return "", errors.New("OAuth token storage failed")
	}
	return result.Access, nil
}

func (o *OAuthClient) AccessToken(ctx context.Context, resource string, forceRefresh bool) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := secureURL(resource); err != nil {
		return "", err
	}
	if o.Store == nil {
		return "", errors.New("missing OAuth token store")
	}
	t, err := o.Store.Load(ctx, o.key(resource))
	if err != nil {
		return "", errors.New("OAuth credentials unavailable")
	}
	if !forceRefresh && t.AccessToken != "" && (t.ExpiresAt.IsZero() || time.Until(t.ExpiresAt) > 30*time.Second) {
		return t.AccessToken, nil
	}
	if t.RefreshToken == "" {
		return "", errors.New("OAuth sign-in required")
	}
	return o.grant(ctx, resource, t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.RefreshToken}})
}
