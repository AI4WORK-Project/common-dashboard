// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package auth implements OIDC authentication via Keycloak (D18/D29:
// Keycloak is the IdP only — it authenticates WHO you are; authorization
// lives in Periscope's grants, not in realm roles). The BFF holds all
// OIDC tokens server-side; the browser only ever sees an opaque session
// cookie. The demo session login remains as a fallback when auth is
// disabled in the config (shortcut ledger).
package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/ai4work/periscope/server/internal/discovery"
)

// Identity is the authenticated human from a verified ID token.
type Identity struct {
	Username string // preferred_username (falls back to email)
	Email    string
	Groups   []string // full paths, e.g. "/role:admin", "/team:demo"
}

// Authenticator drives the OIDC authorization-code flow.
type Authenticator struct {
	cfg         discovery.AuthConfig
	oauth       *oauth2.Config
	verifier    *oidc.IDTokenVerifier
	callbackURL string // externally reachable callback (browser-side)
}

// New builds an Authenticator from the config file. Returns nil (and no
// error) when auth is disabled — callers fall back to the demo login.
func New(ctx context.Context, cfg discovery.AuthConfig, callbackURL string) (*Authenticator, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if cfg.Issuer == "" || cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, fmt.Errorf("auth.enabled requires issuer, clientID and clientSecret")
	}
	// Discovery base: the external issuer when reachable, or the internal
	// in-cluster service URL (chart mode) — the external issuer remains
	// the verification target (the iss claim Keycloak puts in tokens).
	discoveryBase := cfg.Issuer
	if cfg.IssuerInternal != "" {
		discoveryBase = cfg.IssuerInternal
	}
	// When discovering via the internal base, the document's issuer claim
	// is the external URL — go-oidc's InsecureIssuerURLContext supports
	// exactly this: discover here, validate the iss claim there (the
	// external issuer, enforced again by the verifier below).
	pctx := ctx
	if cfg.IssuerInternal != "" {
		pctx = oidc.InsecureIssuerURLContext(ctx, cfg.Issuer)
	}
	provider, err := oidc.NewProvider(pctx, discoveryBase)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery %s: %w", discoveryBase, err)
	}

	endpoints := provider.Endpoint()
	var discClaims struct {
		JwksURI string `json:"jwks_uri"`
	}
	_ = provider.Claims(&discClaims)
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	if cfg.IssuerInternal != "" {
		// Token exchange server-side via the internal URL (the discovery
		// doc carries the external frontend host, unreachable from pods).
		// The AUTH URL stays EXTERNAL — the browser follows that redirect.
		tok := endpoints.TokenURL
		endpoints.TokenURL = rewriteIssuer(oauth2.Endpoint{TokenURL: tok}, cfg.IssuerInternal, cfg.Issuer).TokenURL
		// Verification: issuer claim = the EXTERNAL issuer; JWKS fetched
		// from the internal URL (rewritten from the discovery doc).
		jwks := discClaims.JwksURI
		if jwks != "" {
			jwks = rewriteIssuer(oauth2.Endpoint{TokenURL: jwks}, cfg.IssuerInternal, cfg.Issuer).TokenURL
		}
		verifier = oidc.NewVerifier(cfg.Issuer,
			oidc.NewRemoteKeySet(ctx, jwks),
			&oidc.Config{ClientID: cfg.ClientID})
	}

	return &Authenticator{
		cfg: cfg,
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     endpoints,
			RedirectURL:  callbackURL,
			// Scopes: the groups claim comes from a client-level protocol
			// mapper (realm JSON), not a scope — Keycloak rejects unknown
			// scope names.
			Scopes: []string{oidc.ScopeOpenID, "profile", "email"},
		},
		verifier:    verifier,
		callbackURL: callbackURL,
	}, nil
}

// rewriteIssuer maps URLs discovered via the internal issuer base onto
// the external issuer prefix (token/auth endpoints used server-side).
func rewriteIssuer(ep oauth2.Endpoint, internalBase, externalBase string) oauth2.Endpoint {
	swap := func(u string) string {
		return strings.Replace(u, strings.TrimRight(externalBase, "/"), strings.TrimRight(internalBase, "/"), 1)
	}
	if ep.AuthURL != "" {
		ep.AuthURL = swap(ep.AuthURL)
	}
	if ep.TokenURL != "" {
		ep.TokenURL = swap(ep.TokenURL)
	}
	return ep
}

// AuthCodeURL is the redirect target for the login flow.
func (a *Authenticator) AuthCodeURL(state string) string {
	return a.oauth.AuthCodeURL(state)
}

// CallbackURL is the externally reachable redirect URI.
func (a *Authenticator) CallbackURL() string { return a.callbackURL }

// Exchange verifies the callback code and returns the identity.
func (a *Authenticator) Exchange(ctx context.Context, code string) (*Identity, error) {
	tok, err := a.oauth.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("code exchange: %w", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, fmt.Errorf("no id_token in token response")
	}
	idToken, err := a.verifier.Verify(ctx, rawID)
	if err != nil {
		return nil, fmt.Errorf("id_token verify: %w", err)
	}
	var claims struct {
		PreferredUsername string   `json:"preferred_username"`
		Email             string   `json:"email"`
		Groups            []string `json:"groups"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("id_token claims: %w", err)
	}
	username := claims.PreferredUsername
	if username == "" {
		username = claims.Email
	}
	return &Identity{Username: username, Email: claims.Email, Groups: claims.Groups}, nil
}

// IsAdmin reports membership of the bootstrap admin group (spec D36 —
// the only authorization fact read from the IdP; logins are audited).
func (a *Authenticator) IsAdmin(id *Identity) bool {
	for _, g := range id.Groups {
		if g == "/"+a.cfg.AdminGroup || g == a.cfg.AdminGroup {
			return true
		}
	}
	return false
}
