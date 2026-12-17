// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package proxy is the "authorizing-proxy-in-waiting" (mvp-plan Step 1):
// every embedded tool is reached only through this proxy — spec §6.4.1.
// For the MVP it checks *sessions* and per-user roles (D28); token/cookie
// injection for cluster tools is the A4 pattern in action.
package proxy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/ai4work/periscope/server/internal/discovery"
	"github.com/ai4work/periscope/server/internal/session"
)

// Dialer connects to a companion Service. In-cluster the target is the
// Service DNS name; from a developer host, the port-forward dialer tunnels
// to a backing pod (dev scaffolding, shortcut ledger).
type Dialer interface {
	// Dial returns an address host:port that serves the companion.
	Dial(ctx context.Context, namespace, service string, port int32) (string, error)
	// Reset drops cached connections for (namespace, service) — called
	// before a transparent retry when a freshly restarted pod EOFs.
	Reset(namespace, service string)
}

// CompanionFinder locates the companion Service for (provider, namespace).
type CompanionFinder interface {
	// FindCompanion returns the (home namespace, service, port, ready).
	// The namespace may differ from the request path's namespace for
	// always-on providers (e.g. Headlamp lives in its own namespace).
	FindCompanion(ctx context.Context, namespace, provider string) (ns, service string, port int32, ready bool, err error)
}

// AlwaysOnFinder resolves providers deployed ahead of time and shared
// across namespaces (one fixed Service per provider) — the "always-on"
// activation mode of the plugin framework (vs on-demand companions).
type AlwaysOnFinder struct {
	Services map[string]StaticService // provider type -> location
}

// StaticService is one always-on companion location.
type StaticService struct {
	Namespace string
	Service   string
	Port      int32
}

func (f *AlwaysOnFinder) FindCompanion(_ context.Context, _, provider string) (string, string, int32, bool, error) {
	s, ok := f.Services[provider]
	if !ok {
		return "", "", 0, false, nil
	}
	return s.Namespace, s.Service, s.Port, true, nil
}

// Handler proxies /plugins/{provider}/{namespace}/... to the matching
// companion Service. httputil.ReverseProxy passes WebSocket upgrades
// through natively — validating A7 early (mvp-plan Step 1).
//
// The handler is credential-less: it holds no cluster access of its own.
// Every request resolves the caller's per-user dialer + finder (from
// their uploaded kubeconfig); without one, the request is refused.
type Handler struct {
	sessions  *session.Store
	authorize func(sess session.Session, namespace string) discovery.Role
	forUser   func(sess session.Session) (Dialer, CompanionFinder)
	// keepPathFor overrides per provider: base-url-aware companions
	// (mongo-express with ME_CONFIG_SITE_BASEURL, Headlamp) need their
	// full proxied path; others (Adminer) need strip-to-rest.
	keepPathFor func(provider string) bool
	// injectCookies adds upstream cookies per (session, provider, namespace)
	// — cluster-tool auth (e.g. Headlamp's token cookies), minted
	// server-side from the user's kubeconfig; nothing reaches the browser.
	injectCookies func(sess session.Session, provider, namespace string) []*http.Cookie
}

// SetUserResources installs per-user dialer/finder resolution (the ONLY
// source of cluster access: the caller's uploaded kubeconfig).
func (h *Handler) SetUserResources(f func(sess session.Session) (Dialer, CompanionFinder)) {
	h.forUser = f
}

// SetAuthorizer installs the role resolver (D28 enforcement point).
func (h *Handler) SetAuthorizer(f func(sess session.Session, namespace string) discovery.Role) {
	h.authorize = f
}

// SetKeepPathFor installs the per-provider full-path rule.
func (h *Handler) SetKeepPathFor(f func(provider string) bool) { h.keepPathFor = f }

// SetCookieInjector installs the upstream cookie injection hook.
func (h *Handler) SetCookieInjector(f func(sess session.Session, provider, namespace string) []*http.Cookie) {
	h.injectCookies = f
}

func (h *Handler) wantsFullPath(provider string) bool {
	if h.keepPathFor != nil && h.keepPathFor(provider) {
		return true
	}
	return false
}

// NewHandler creates a credential-less proxy handler.
func NewHandler(sessions *session.Store) *Handler {
	return &Handler{sessions: sessions}
}

// responseCapture records whether the proxied request failed at the
// transport level (for the transparent retry), while preserving streaming
// (Flush) for WebSocket/EventSource passthrough.
type responseCapture struct {
	http.ResponseWriter
	ferr         error
	wroteHeader  bool
	suppressCode int // 0 = normal; else swallow status+body (fallback router)
}

func (c *responseCapture) WriteHeader(code int) {
	if c.suppressCode != 0 && (code == http.StatusServiceUnavailable || code == http.StatusBadGateway) {
		c.wroteHeader = true
		return // swallow; fallback router will re-answer
	}
	if !c.wroteHeader {
		c.wroteHeader = true
		c.ResponseWriter.WriteHeader(code)
	}
}

func (c *responseCapture) Write(b []byte) (int, error) {
	if c.suppressCode != 0 && !c.wroteHeader {
		// suppressed response body
		return len(b), nil
	}
	return c.ResponseWriter.Write(b)
}

func (c *responseCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Per-request session + role checks — D28's enforcement point.
	sess, ok := h.sessions.Get(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	user := sess.Username
	if h.forUser == nil {
		http.Error(w, "server misconfigured: no per-user resources", http.StatusInternalServerError)
		return
	}
	dialer, finder := h.forUser(sess)
	if dialer == nil || finder == nil {
		http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
		return
	}

	// /plugins/{provider}/{namespace}/...
	rest := strings.TrimPrefix(r.URL.Path, "/plugins/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		http.Error(w, "bad plugin path", http.StatusBadRequest)
		return
	}
	// Root without trailing slash: redirect so relative asset URLs
	// resolve under the proxied prefix, not the shell origin.
	if len(parts) == 2 {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
		return
	}
	provider, namespace := parts[0], parts[1]

	// Authorization (D28): resolve the user's role on THIS namespace;
	// an ungranted user gets a bare 404 — "the instance does not exist
	// for them". Viewers are read-only at the proxy (GET/HEAD only);
	// write enforcement inside tools is A1 (read-only credentials),
	// future work.
	role := discovery.RoleNone
	if h.authorize != nil {
		role = h.authorize(sess, namespace)
	}
	if role == discovery.RoleNone {
		http.NotFound(w, r)
		return
	}
	if !role.AtLeast(discovery.RoleDeveloper) && r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "read-only role", http.StatusForbidden)
		return
	}

	svcNS, svcName, port, ready, err := finder.FindCompanion(r.Context(), namespace, provider)
	if err != nil || !ready {
		// Prefer the finder's own explanation (presence/verification
		// checks produce user-facing messages); generic fallback otherwise.
		msg := "companion not running (spawn it first)"
		if err != nil {
			msg = err.Error()
		} else if provider == "headlamp" {
			msg = "headlamp is not deployed in this cluster"
		}
		http.Error(w, msg, http.StatusServiceUnavailable)
		return
	}

	addr, err := dialer.Dial(r.Context(), svcNS, svcName, port)
	if err != nil {
		http.Error(w, fmt.Sprintf("companion unreachable: %v", err), http.StatusBadGateway)
		return
	}

	// serveOnce proxies one attempt; the capture reports transport-level
	// failure via ferr (not HTTP status errors from the tool itself).
	serveOnce := func(rw http.ResponseWriter, req *http.Request) error {
		target := &url.URL{Scheme: "http", Host: addr, Path: "/"}
		origPath := req.URL.Path // original (pre-rewrite) path — cache policy
		rec := &responseCapture{ResponseWriter: rw}
		rp := &httputil.ReverseProxy{ // Rewrite only — Director must stay unset
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target) // sets scheme/host, joins target path
				if h.wantsFullPath(provider) {
					// Base-url-aware providers: keep the original path so
					// their base-URL-relative routing stays intact.
					pr.Out.URL.Path = req.URL.Path
					pr.Out.URL.RawPath = req.URL.RawPath
				} else {
					// Default: strip /plugins/{provider}/{namespace}.
					sub := strings.Join(parts[2:], "/")
					pr.Out.URL.Path = "/" + sub
					pr.Out.URL.RawPath = ""
				}
				// Identity headers: the pattern future role enforcement
				// (A4, header injection) builds on.
				pr.Out.Header.Set("X-Periscope-User", user)
				pr.Out.Header.Set("X-Periscope-Provider", provider)
				pr.Out.Header.Set("X-Periscope-Namespace", namespace)
				// Upstream auth cookies (cluster-tool tokens):
				// per-request injection, server-side only.
				if h.injectCookies != nil {
					for _, ck := range h.injectCookies(sess, provider, namespace) {
						pr.Out.AddCookie(ck)
					}
				}
			},
			ModifyResponse: func(resp *http.Response) error {
				// The proxy IS the embedder (§6.4.1): tools are only ever
				// loaded inside the shell's iframe behind this route, so
				// frame refusals (Adminer's unconditional
				// X-Frame-Options: deny) are relaxed to same-origin.
				if resp.Header.Get("X-Frame-Options") != "" {
					resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
				}
				// Cache policy for embedded-tool assets: the upstream tools
				// (Grafana) serve content-hashed files under public/build with
				// no cache headers — a browser-cached index.html then
				// references OLD hashes that 404, and the tool boots into an
				// eternal spinner ("Diagnostics tab hangs on Loading…").
				// Content-hashed paths are immutable; everything else
				// (index.html, api) must revalidate.
				p := origPath
				if strings.HasPrefix(p, "/plugins/") {
					// origPath is /plugins/{provider}/{namespace}/rest — strip
					// TWO segments (provider + namespace) to get the tool path
					rest := strings.TrimPrefix(p, "/plugins/")
					if i := strings.Index(rest, "/"); i >= 0 {
						rest = rest[i+1:] // drop provider
						if j := strings.Index(rest, "/"); j >= 0 {
							rest = rest[j:] // drop namespace, keep /asset/path
						} else {
							rest = "/"
						}
					}
					p = rest
				}
				if strings.HasPrefix(p, "/public/build/") || strings.HasPrefix(p, "/public/img/") || strings.HasPrefix(p, "/assets/") {
					resp.Header.Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					resp.Header.Set("Cache-Control", "no-cache")
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				rec.ferr = err
				http.Error(w, "companion request failed: "+err.Error(), http.StatusBadGateway)
			},
			Transport: &http.Transport{ResponseHeaderTimeout: 30 * time.Second},
		}
		rp.ServeHTTP(rec, req)
		return rec.ferr
	}

	if serr := serveOnce(w, r); serr != nil && isConnErr(serr) {
		// Transparent retry for the deploy window: a freshly restarted
		// pod accepts the tunnel then EOFs until its port binds. Reset
		// cached tunnels and retry once — safe, non-WebSocket requests
		// only (methods that might have partially written are excluded).
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead
		noWS := !strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
		if safe && noWS {
			dialer.Reset(svcNS, svcName)
			if _, e := dialer.Dial(r.Context(), svcNS, svcName, port); e == nil {
				r2 := r.Clone(r.Context())
				_ = serveOnce(w, r2) // if this fails too, the error is already written
			}
		}
	}
}

// isConnErr: transport-level failures worth a retry (EOF, refused, reset) —
// not HTTP status errors from the tool itself.
func isConnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, m := range []string{"eof", "connection refused", "connection reset", "no such host"} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

// NewFallbackHandler routes by provider: always-on providers go to the
// secondary handler, everything else to the primary (on-demand
// companions). Routing happens BEFORE either handler touches the
// ResponseWriter — a capture-and-retry design would leak the first
// handler's http.Error headers (Content-Type, nosniff) into the response.
func NewFallbackHandler(primary, secondary *Handler, isSecondaryProvider func(provider string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSecondaryProvider != nil {
			rest := strings.TrimPrefix(r.URL.Path, "/plugins/")
			if provider := strings.SplitN(rest, "/", 2)[0]; provider != "" && isSecondaryProvider(provider) {
				secondary.ServeHTTP(w, r)
				return
			}
		}
		primary.ServeHTTP(w, r)
	})
}
