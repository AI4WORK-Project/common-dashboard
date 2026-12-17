// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package session implements server-side sessions (in-memory store,
// cookie-carried). The store carries the authenticated identity (from
// OIDC, or the demo login fallback) — authorization is resolved per
// request by the authz resolver, not stored here.
package session

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
)

const cookieName = "periscope_session"

// Session is the authenticated identity behind a cookie.
type Session struct {
	Username string
	Groups   []string
	Demo     bool // demo-login fallback (no Keycloak)
}

// Store is an in-memory session store keyed by opaque token.
type Store struct {
	mu    sync.RWMutex
	items map[string]Session
}

func NewStore() *Store {
	return &Store{items: map[string]Session{}}
}

// Create issues a session and sets the cookie on the response.
func (s *Store) Create(w http.ResponseWriter, sess Session) error {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	token := hex.EncodeToString(buf)

	s.mu.Lock()
	s.items[token] = sess
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    token,
		Path:     "/", // covers /api and /plugins
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// Secure: set when served over TLS (dev runs plain HTTP).
	})
	return nil
}

// Get returns the session for the request's cookie.
func (s *Store) Get(r *http.Request) (Session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return Session{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.items[c.Value]
	return sess, ok
}

// Destroy clears the session and expires the cookie.
func (s *Store) Destroy(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.items, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
