// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Periscope server (MVP): one Go binary providing
//
//   - OIDC login via Keycloak (BFF-held tokens; demo fallback when disabled)
//   - per-user kubeconfig upload — the ONLY source of cluster access
//   - discovery of known tools (mongodb, postgres) in the user's namespaces
//   - companion spawning (mongo-express, Adminer) with environment gating
//   - cluster tools (Headlamp) with server-side SA-token cookie injection
//   - the embedded-tool proxy at /plugins/{provider}/{namespace}/...
//   - static SPA serving (--static)
//
// The server is credential-less: it holds no cluster access of its own.
// See ../README.md for decisions and the shortcut ledger.
package main

import (
		"crypto/sha256"
"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	intstr "k8s.io/apimachinery/pkg/util/intstr"
	clientauthn "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"slices"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ai4work/periscope/server/internal/auth"
	"github.com/ai4work/periscope/server/internal/authz"
	"github.com/ai4work/periscope/server/internal/discovery"
	"github.com/ai4work/periscope/server/internal/engine"
	"github.com/ai4work/periscope/server/internal/providers"
	"github.com/ai4work/periscope/server/internal/providers/elasticsearch"
	"github.com/ai4work/periscope/server/internal/providers/manifests"
	"github.com/ai4work/periscope/server/internal/providers/mongodb"
	"github.com/ai4work/periscope/server/internal/providers/postgres"
	"github.com/ai4work/periscope/server/internal/proxy"
	"github.com/ai4work/periscope/server/internal/resources"
	"github.com/ai4work/periscope/server/internal/session"
	"github.com/ai4work/periscope/server/internal/tools/diagnostics"
	"github.com/ai4work/periscope/server/internal/tools/headlamp"
	logstool "github.com/ai4work/periscope/server/internal/tools/logs"
	"github.com/ai4work/periscope/server/internal/tools/metrics"
	"github.com/ai4work/periscope/server/internal/userclusters"
)

func main() {
	var (
		configPath   = flag.String("config", "config.yaml", "platform config file")
		addr         = flag.String("addr", ":8080", "listen address")
		staticDir    = flag.String("static", "", "serve the SPA from this directory (e.g. ../shell/dist)")
		user         = flag.String("user", envOr("PERISCOPE_USER", "demo"), "demo login username (fallback auth only)")
		pass         = flag.String("password", envOr("PERISCOPE_PASSWORD", "demo"), "demo login password (fallback auth only)")
		callback     = flag.String("auth-callback", "", "externally reachable OIDC callback URL (default: Vite dev server :5173, or the server origin when --static is set; env PERISCOPE_AUTH_CALLBACK)")
		headlampNS   = flag.String("headlamp-namespace", envOr("PERISCOPE_HEADLAMP_NS", "inspect-system"), "namespace of a pre-deployed Headlamp, if any (empty string disables the static route)")
		dataDir      = flag.String("data-dir", envOr("PERISCOPE_DATA_DIR", "data"), "directory storing uploaded kubeconfigs (0600 files)")
		inCluster    = flag.Bool("in-cluster", false, "proxy dials companion Services directly (server runs in-cluster); default uses the dev port-forward dialer")
		defaultSA    = flag.Bool("default-in-cluster", false, "use the pod's ServiceAccount as the default identity for users without an uploaded kubeconfig (BYO kubeconfig stays authoritative once uploaded)")
		manifestsDir = flag.String("manifests-dir", envOr("PERISCOPE_MANIFESTS_DIR", ""), "directory of declarative tool manifests (*.yaml); empty disables")
		toolNS       = flag.String("tool-namespace", "", "namespace for the cluster-view tool (headlamp). Default: the pod's own namespace when in-cluster (cluster tools live with the platform, not in inspected namespaces)")
	)
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := discovery.LoadConfig(*configPath)
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}

	// OIDC callback default: the browser flow lives where the SPA is
	// reachable — Vite dev server when there is no built shell to serve,
	// the server's own origin when it serves the SPA itself.
	if *callback == "" {
		if *staticDir != "" {
			*callback = fmt.Sprintf("http://localhost%s/api/auth/callback", portOf(*addr))
		} else {
			*callback = "http://localhost:5173/api/auth/callback"
		}
	}

	// Credential-less server: no cluster access at startup. Every user's
	// access comes from their uploaded kubeconfig (README ledger 4b).
	sch := buildScheme()

	// Per-user uploaded kubeconfigs (bring-your-own-access).
	registryUC, err := userclusters.NewRegistry(*dataDir, sch, cfg.ConfigCandidates(), log)
	if err != nil {
		log.Error("usercluster store", "err", err)
		os.Exit(1)
	}
	// candidates already installed via NewRegistry — the startup reload
	// needs them for the per-identity access evaluation
	// per-user Loki tenant IDs (server-side persistence; see TenantStore)
	tenants, err := diagnostics.NewTenantStore(filepath.Join(*dataDir, "diag-tenants.json"))
	if err != nil {
		log.Error("tenant store", "err", err)
		os.Exit(1)
	}
	// cluster tools (headlamp) deploy into the PLATFORM namespace, not the
	// inspected one: with in-cluster mode the pod's own namespace is the
	// natural home; a flag overrides it for exotic setups.
	toolNamespace := *toolNS
	if toolNamespace == "" && *inCluster {
		if b, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace"); err == nil {
			toolNamespace = strings.TrimSpace(string(b))
		}
	}
	registryUC.SetInCluster(*inCluster)
	if *defaultSA {
		if err := registryUC.EnsureInClusterFallback(registryUC.Scheme()); err != nil {
			log.Warn("in-cluster SA fallback unavailable", "err", err)
		}
	}
	registryUC.SetDialerBuilder(func(rc *rest.Config) (interface{}, error) {
		// When the server runs in-cluster, prefer Service DNS — it reaches
		// the user's services without an SPDY tunnel. This includes kube-
		// configs pointing at the SAME cluster through a different API
		// address (external/LB IP): sameCluster's host comparison misses
		// those, and the port-forward path then breaks the metrics/diag
		// pushes. The fallback dialer probes Service DNS reachability per
		// dial and tunnels only when the service is not resolvable
		// (genuinely foreign cluster). When NOT in-cluster (dev host),
		// everything tunnels.
		pf, err := proxy.NewPortForwardDialer(rc)
		if err != nil {
			return nil, err
		}
		if *inCluster {
			return proxy.FallbackDialer{
				Primary:   proxy.ClusterDialer{},
				Secondary: pf,
			}, nil
		}
		return pf, nil
	})
	// The startup reload inside NewRegistry ran without a builder — build
	// the missing proxy dialers now (otherwise every proxied request
	// 412s "no cluster connected" until a manual kubeconfig re-upload).
	registryUC.EnsureDialers()

	// OIDC (Keycloak) — nil when auth.enabled=false (demo fallback mode).
	authn, err := auth.New(context.Background(), cfg.Auth, *callback)
	if err != nil {
		log.Error("auth", "err", err)
		os.Exit(1)
	}
	if authn != nil {
		log.Info("oidc auth enabled", "issuer", cfg.Auth.Issuer, "client", cfg.Auth.ClientID)
	} else {
		log.Warn("oidc auth DISABLED — demo session login active (prototype only)")
	}

	// Static always-on providers (optional): a Headlamp deployed ahead of
	// time in a known namespace. Spawned tools are found by label instead.
	alwaysOn := &proxy.AlwaysOnFinder{Services: map[string]proxy.StaticService{}}
	if *headlampNS != "" {
		alwaysOn.Services["headlamp"] = proxy.StaticService{Namespace: *headlampNS, Service: "headlamp", Port: 80}
	}

	registry := providers.NewRegistry()
	// Native providers: only the fallbacks that have no manifest
	// equivalent yet (all three catalog tools are declarative now —
	// native code stays compiled as a last-resort safety net but is
	// registered ONLY when its manifest is absent).
	registry.Register(mongodb.New())
	registry.Register(postgres.New())
	registry.Register(elasticsearch.New())

	// Declarative tools (spec §6.2): every *.yaml in --manifests-dir
	// materializes a full Provider (detect + catalog + companion build)
	// at startup. Adding a tool type = adding a file + restart; no
	// recompile. Malformed files are reported and skipped — one bad
	// manifest must not take the platform down.
	manifestLoaded := false
	if *manifestsDir != "" {
		loaded, errs := manifests.LoadDir(*manifestsDir)
		for _, e := range errs {
			log.Warn("tool manifest rejected", "err", e)
		}
		for _, m := range loaded {
			registry.Register(manifests.NewProvider(m))
			log.Info("declarative tool registered", "type", m.ID, "companions", len(m.Companions))
		}
		manifestLoaded = len(loaded) > 0 || len(errs) > 0
		// Hot reload: edit/add/remove a manifest file → the tool set
		// updates within a minute; no platform restart.
		manifests.StartReloader(*manifestsDir, registry, slogLogger{log}, 30*time.Second, manifestLoaded)
	}

	disc := discovery.New(cfg, registry)
	applier := resources.NewApplier(sch)
	eng := engine.New(applier, registry, cfg, log)
	sessions := session.NewStore()
	resolver := authz.New(cfg)

	// Per-user proxy resources: ONLY the user's uploaded kubeconfig — the
	// server holds no cluster access of its own.
	// platform-namespace client: the pod's own ServiceAccount — used to
	// deploy/inspect cluster tools in the platform namespace, where the
	// USER's identity intentionally has no rights.
	var platClient ctrlclient.Client
	var platRest *rest.Config
	if *inCluster {
		if cfg, err := rest.InClusterConfig(); err == nil {
			platRest = cfg
			if c, err := ctrlclient.New(cfg, ctrlclient.Options{Scheme: sch}); err == nil {
				platClient = c
			} else {
				log.Warn("platform client build failed", "err", err)
			}
		}
	}
	userResources := func(sess session.Session) (proxy.Dialer, proxy.CompanionFinder) {
		uc, ok := registryUC.Get(sess.Username, "")
		if !ok {
			return nil, nil
		}
		// Per-user headlamp first: its map follows the USER's kubeconfig.
		// The finder resolves the user's own instance in the platform ns.
		// The same finder resolves the per-user diagnostics stack (Grafana).
		if platClient != nil && toolNamespace != "" {
			_, hasHeadlamp := apiToolExists(context.Background(), platClient, toolNamespace, userToolName(headlamp.Name, sess.Username))
			_, hasDiag := apiToolExists(context.Background(), platClient, toolNamespace, diagnostics.GrafanaName(sess.Username))
			if hasHeadlamp || hasDiag {
				if d, ok := registryUC.Dialer(sess.Username, ""); ok {
					if pd, ok := d.(proxy.Dialer); ok {
						return pd, &userToolFinder{
							clusters: registryUC,
							disc:     disc,
							plat:     platClient,
							toolNS:   toolNamespace,
							user:     sess.Username,
							fallback: &fallbackFinder{
								primary:   &companionFinder{c: uc.Client},
								secondary: alwaysOn,
								verify:    serviceAccessible(uc.Client),
							},
						}
					}
				}
			}
		}
		// per-user dialer when registered; the in-cluster SA fallback
		// ("*sa") has none — build its dialer from the rest config on
		// the fly (cached inside the registry's dialer map thereafter).
		pd, ok := func() (proxy.Dialer, bool) {
			if d, ok := registryUC.Dialer(sess.Username, ""); ok {
				if pd, ok := d.(proxy.Dialer); ok {
					return pd, true
				}
			}
			if d, ok := registryUC.Dialer("*sa", "default"); ok {
				if pd, ok := d.(proxy.Dialer); ok {
					return pd, true
				}
			}
			return nil, false
		}()
		if ok {
			// Label-located companions first; static always-on
			// providers as fallback — both in the USER's cluster via
			// their dialer, with presence verification so missing
			// tools get a clear message, not a raw RBAC error.
			return pd, &fallbackFinder{
				primary:   &companionFinder{c: uc.Client},
				secondary: alwaysOn,
				verify:    serviceAccessible(uc.Client),
			}
		}
		return nil, nil
	}

	mux := http.NewServeMux()
	registerAPI(mux, sessions, disc, eng, resolver, authn, registryUC, applier, alwaysOn, userResources, *user, *pass, toolNamespace, platClient, platRest, tenants, log)

	if *staticDir != "" {
		mux.Handle("/", spaFileServer(http.Dir(*staticDir)))
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				fmt.Fprintln(w, "Periscope server is running — serve the SPA with --static")
				return
			}
			http.NotFound(w, r)
		})
	}

	log.Info("periscope server starting", "addr", *addr, "inCluster", *inCluster)
	srv := &http.Server{Addr: *addr, Handler: mux}
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server", "err", err)
		os.Exit(1)
	}
}

// --- proxy-side finders ----------------------------------------------------

// fallbackFinder tries on-demand (label-located) companions first, then
// static always-on providers — in the user's own cluster. Static hits are
// verified against the user's client so a kubeconfig without access to
// the always-on namespace yields a clear message, not a raw RBAC error.
type fallbackFinder struct {
	primary, secondary proxy.CompanionFinder
	verify             func(ctx context.Context, ns, service string) error
}

func (f *fallbackFinder) FindCompanion(ctx context.Context, namespace, provider string) (string, string, int32, bool, error) {
	ns, name, port, ready, err := f.primary.FindCompanion(ctx, namespace, provider)
	if err == nil && ready {
		return ns, name, port, true, nil
	}
	ns, name, port, ready, err = f.secondary.FindCompanion(ctx, namespace, provider)
	if err != nil || !ready {
		return "", "", 0, false, nil
	}
	if f.verify != nil {
		if verr := f.verify(ctx, ns, name); verr != nil {
			return "", "", 0, false, verr // surfaces as a clear 503 message
		}
	}
	return ns, name, port, true, nil
}

// serviceAccessible verifies an always-on service exists and is gettable
// with the user's own credentials.
func serviceAccessible(c ctrlclient.Client) func(ctx context.Context, ns, service string) error {
	return func(ctx context.Context, ns, service string) error {
		var svc corev1.Service
		if err := c.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: service}, &svc); err != nil {
			return fmt.Errorf("tool not available in your cluster (%s/%s): %v", ns, service, err)
		}
		return nil
	}
}

// companionFinder locates the companion Service for (provider, namespace)
// by Periscope's labels — the proxy's routing table is cluster state.
type companionFinder struct {
	c ctrlclient.Client
}

func (f *companionFinder) FindCompanion(ctx context.Context, namespace, provider string) (string, string, int32, bool, error) {
	var svcs corev1.ServiceList
	err := f.c.List(ctx, &svcs, ctrlclient.InNamespace(namespace), ctrlclient.MatchingLabels{
		providers.LabelManagedBy: "periscope",
		providers.LabelProvider:  provider,
	})
	if err != nil {
		return "", "", 0, false, err
	}
	if len(svcs.Items) == 0 {
		return "", "", 0, false, nil
	}
	// Route the admin-UI companion (the iframe tool); other companions
	// (metrics exporters) expose data endpoints, never the proxy path.
	for i := range svcs.Items {
		if svcs.Items[i].Labels[providers.LabelCompanion] == "admin-ui" {
			svc := svcs.Items[i]
			if len(svc.Spec.Ports) == 0 {
				return svc.Namespace, svc.Name, 0, false, nil
			}
			return svc.Namespace, svc.Name, svc.Spec.Ports[0].Port, true, nil
		}
	}
	svc := svcs.Items[0]
	if len(svc.Spec.Ports) == 0 {
		return svc.Namespace, svc.Name, 0, false, nil
	}
	return svc.Namespace, svc.Name, svc.Spec.Ports[0].Port, true, nil
}

// --- API ------------------------------------------------------------------

type apiServer struct {
	sessions   *session.Store
	disc       *discovery.Service
	eng        *engine.Engine
	resolver   *authz.Resolver
	authn      *auth.Authenticator // nil when auth disabled
	userRes    func(sess session.Session) (proxy.Dialer, proxy.CompanionFinder)
	toolNS     string            // cluster-view tool home namespace ("" = request-provided)
	platClient ctrlclient.Client // in-cluster identity client — platform-namespace deploys
	platRest   *rest.Config      // its rest config — platform-namespace token minting
	clusters   *userclusters.Registry
	applier    *resources.Applier

	tokMu           sync.Mutex
	tokCache        map[string]tokEntry // user/namespace -> minted cluster-tool token
	tokWarned       map[string]bool
	user            string
	pass            string
	log             *slog.Logger
	metricsShippers *metrics.Manager
	diagShippers    *diagnostics.Manager
	tenants         *diagnostics.TenantStore
}

type tokEntry struct {
	token     string
	expiresAt time.Time
}

func registerAPI(mux *http.ServeMux, sessions *session.Store, disc *discovery.Service, eng *engine.Engine, resolver *authz.Resolver, authn *auth.Authenticator, clusters *userclusters.Registry, applier *resources.Applier, alwaysOn *proxy.AlwaysOnFinder, userResources func(sess session.Session) (proxy.Dialer, proxy.CompanionFinder), user, pass, toolNamespace string, platClient ctrlclient.Client, platRest *rest.Config, tenants *diagnostics.TenantStore, log *slog.Logger) {
	api := &apiServer{
		sessions: sessions, disc: disc, eng: eng, resolver: resolver, authn: authn,
		clusters: clusters, applier: applier, userRes: userResources, toolNS: toolNamespace,
		platClient: platClient, platRest: platRest,
		metricsShippers: metrics.NewManager(),
		diagShippers:    diagnostics.NewManager(),
		tenants:         tenants,
		tokCache:        map[string]tokEntry{}, tokWarned: map[string]bool{},
		user: user, pass: pass, log: log,
	}

	// --- authentication ---------------------------------------------------

	if authn != nil {
		// OIDC authorization-code flow (D18). Tokens live server-side in
		// the BFF; the browser only receives an opaque session cookie.
		mux.HandleFunc("GET /api/auth/login", api.oidcLogin)
		mux.HandleFunc("GET /api/auth/callback", api.oidcCallback)
	} else {
		mux.HandleFunc("POST /api/login", api.demoLogin)
	}

	// Liveness/readiness endpoint — unauthenticated by design.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		sessions.Destroy(w, r)
		writeJSON(w, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessions.Get(r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		role := "user"
		if resolver.IsAdmin(authz.Subject{Username: sess.Username, Groups: sess.Groups}) {
			role = "admin"
		}
		writeJSON(w, map[string]any{"username": sess.Username, "demo": sess.Demo, "globalRole": role})
	})

	// --- kubeconfig (bring-your-own-access) -------------------------------

	mux.Handle("POST /api/kubeconfig", requireSession(sessions, http.HandlerFunc(api.uploadKubeconfig)))
	mux.Handle("GET /api/kubeconfig", requireSession(sessions, http.HandlerFunc(api.kubeconfigStatus)))
	mux.Handle("DELETE /api/kubeconfig", requireSession(sessions, http.HandlerFunc(api.disconnectKubeconfig)))
	mux.Handle("GET /api/mynamespaces", requireSession(sessions, http.HandlerFunc(api.listMyNamespaces)))
	mux.Handle("POST /api/mynamespaces", requireSession(sessions, http.HandlerFunc(api.addMyNamespace)))
	mux.Handle("DELETE /api/mynamespaces", requireSession(sessions, http.HandlerFunc(api.removeMyNamespace)))
	mux.HandleFunc("GET /api/clusters/", func(w http.ResponseWriter, r *http.Request) {
		// path: /api/clusters/{name}/namespaces
		parts := strings.TrimPrefix(r.URL.Path, "/api/clusters/")
		parts = strings.TrimSuffix(parts, "/namespaces")
		if parts == "" || parts == r.URL.Path {
			http.Error(w, "cluster name required", http.StatusBadRequest)
			return
		}
		requireSession(sessions, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			api.listClusterNamespaces(w, r, parts)
		})).ServeHTTP(w, r)
	})

	// --- discovery + spawn -------------------------------------------------

	mux.Handle("GET /api/namespaces", requireSession(sessions, http.HandlerFunc(api.listNamespaces)))

	type spawnRequest struct {
		Namespace string `json:"namespace"`
		Type      string `json:"type"`
		Service   string `json:"service"`
		Port      int32  `json:"port"`
		Companion string `json:"companion"` // catalog id; default "admin-ui"
	}
	mux.Handle("POST /api/companions/spawn", requireSession(sessions, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _ := sessions.Get(r)
		uc, hasOwn := api.clusters.Get(sess.Username, "")
		if !hasOwn {
			http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
			return
		}
		var req spawnRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.Companion == "" {
			req.Companion = "admin-ui"
		}
		if req.Namespace == "" || req.Type == "" || req.Service == "" || req.Port == 0 {
			http.Error(w, "namespace, type, service and port are required", http.StatusBadRequest)
			return
		}
		// Only detections the discovery view actually reported may be
		// spawned — the server recomputes state rather than trusting the UI.
		res, err := disc.One(r.Context(), uc.Client, req.Namespace)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var match *providers.Detection
		for i := range res.Detections {
			d := res.Detections[i]
			if d.Type == req.Type && d.Service == req.Service && d.Port == req.Port {
				match = &d
				break
			}
		}
		if match == nil {
			http.Error(w, "no such detection in this namespace", http.StatusNotFound)
			return
		}
		result, err := eng.Spawn(r.Context(), uc.Client, *match, req.Companion)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, result)
	})))

	type undeployRequest struct {
		Namespace string `json:"namespace"`
		Type      string `json:"type"`
		Service   string `json:"service"`
		Port      int32  `json:"port"`
		Companion string `json:"companion"`
	}
	mux.Handle("DELETE /api/companions/undeploy", requireSession(sessions, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _ := sessions.Get(r)
		uc, hasOwn := api.clusters.Get(sess.Username, "")
		if !hasOwn {
			http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
			return
		}
		var req undeployRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Companion == "" ||
			req.Namespace == "" || req.Type == "" || req.Service == "" {
			http.Error(w, "namespace, type, service and companion are required", http.StatusBadRequest)
			return
		}
		if err := eng.Undeploy(r.Context(), uc.Client, providers.Detection{
			Namespace: req.Namespace, Type: req.Type, Service: req.Service, Port: req.Port,
		}, req.Companion); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	})))

	// --- cluster tools ------------------------------------------------------

	mux.Handle("GET /api/tools", requireSession(sessions, http.HandlerFunc(api.toolsStatus)))
	mux.Handle("POST /api/tools/headlamp", requireSession(sessions, http.HandlerFunc(api.deployHeadlamp)))
	mux.Handle("DELETE /api/tools/headlamp", requireSession(sessions, http.HandlerFunc(api.undeployHeadlamp)))
	mux.Handle("POST /api/tools/diagnostics", requireSession(sessions, http.HandlerFunc(api.deployDiagnostics)))
	mux.Handle("DELETE /api/tools/diagnostics", requireSession(sessions, http.HandlerFunc(api.undeployDiagnostics)))
	mux.Handle("GET /api/metrics/summary", requireSession(sessions, http.HandlerFunc(api.metricsSummary)))
	mux.Handle("GET /api/metrics/history", requireSession(sessions, http.HandlerFunc(api.metricsHistory)))

	// --- embedded-tool proxy (per-user credentials) --------------------------

	onDemand := proxy.NewHandler(sessions)
	onDemand.SetUserResources(userResources)
	// Per-provider path mode: base-url-aware companions get the original
	// request path; others get strip-to-rest.
	onDemand.SetKeepPathFor(func(provider string) bool {
		if provider == "headlamp" || provider == diagnostics.ProviderType {
			return true // spawned per-namespace; sub-path aware tools
		}
		if p, ok := disc.Providers().Get(provider); ok {
			if pm, capable := p.(providers.PathModeAware); capable {
				return pm.KeepFullPath()
			}
		}
		return false
	})
	alwaysOnHandler := proxy.NewHandler(sessions)
	alwaysOnHandler.SetKeepPathFor(func(_ string) bool { return true }) // headlamp serves under its own base URL
	alwaysOnHandler.SetUserResources(userResources)
	for _, h := range []*proxy.Handler{onDemand, alwaysOnHandler} {
		h.SetAuthorizer(func(sess session.Session, namespace string) discovery.Role {
			// Bring-your-own-access: the user's kubeconfig RBAC governs
			// their own cluster; Periscope treats them as maintainer (the
			// environment gate still denies admin-UI spawns in production).
			// Without a kubeconfig: no role → every route refuses.
			if _, ok := clusters.Get(sess.Username, ""); ok {
				return discovery.RoleMaintainer
			}
			return discovery.RoleNone
		})
		h.SetCookieInjector(api.cookieInjectorFor())
	}
	mux.Handle("/plugins/", proxy.NewFallbackHandler(onDemand, alwaysOnHandler, func(provider string) bool {
		_, ok := alwaysOn.Services[provider]
		return ok
	}))
}

// --- authentication handlers ------------------------------------------------

// oidcLogin starts the authorization-code flow.
func (api *apiServer) oidcLogin(w http.ResponseWriter, r *http.Request) {
	state := randomState()
	// State is bound to a pre-session cookie (CSRF protection for the
	// flow); verified at the callback.
	http.SetCookie(w, &http.Cookie{
		Name: "periscope_oidc_state", Value: state, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600,
	})
	http.Redirect(w, r, api.authn.AuthCodeURL(state), http.StatusFound)
}

// oidcCallback completes the flow: exchange + verify + session.
func (api *apiServer) oidcCallback(w http.ResponseWriter, r *http.Request) {
	stateCookie, err := r.Cookie("periscope_oidc_state")
	if err != nil || stateCookie.Value == "" || r.URL.Query().Get("state") != stateCookie.Value {
		http.Error(w, "invalid oauth state", http.StatusBadRequest)
		return
	}
	id, err := api.authn.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		api.log.Error("oidc callback", "err", err)
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	// D36: every login by a role:admin member is audited.
	if api.resolver.IsAdmin(authz.Subject{Username: id.Username, Groups: id.Groups}) {
		api.log.Warn("admin-elevation: role:admin member logged in", "user", id.Username)
	}
	api.log.Info("login", "user", id.Username, "groups", id.Groups)
	if err := api.sessions.Create(w, session.Session{Username: id.Username, Groups: id.Groups}); err != nil {
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "periscope_oidc_state", Value: "", Path: "/", MaxAge: -1})
	// Return to the SPA: the callback URL's origin is where the browser
	// flow lives (Vite dev server or the static shell).
	if cb, err := url.Parse(api.authn.CallbackURL()); err == nil && cb.Host != "" {
		http.Redirect(w, r, cb.Scheme+"://"+cb.Host+"/", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// demoLogin is the pre-auth fallback (shortcut ledger): single user,
// in-memory, no groups. Disabled when auth.enabled=true.
func (api *apiServer) demoLogin(w http.ResponseWriter, r *http.Request) {
	var creds struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&creds); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if creds.Username != api.user || creds.Password != api.pass {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}
	if err := api.sessions.Create(w, session.Session{Username: creds.Username, Demo: true}); err != nil {
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	api.log.Info("login (demo fallback)", "user", creds.Username)
	writeJSON(w, map[string]string{"username": creds.Username})
}

// --- kubeconfig handlers ------------------------------------------------------

// uploadKubeconfig handles POST /api/kubeconfig (multipart field
// "kubeconfig"): validate + store server-side; never sent back.
func (api *apiServer) uploadKubeconfig(w http.ResponseWriter, r *http.Request) {
	// Cluster-touching calls below (locateUserHeadlamp, spawnUserHeadlamp)
	// go through a bounded context — an unreachable cluster must not hang
	// the upload response indefinitely.
	uploadCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	r = r.WithContext(uploadCtx)
	sess, _ := api.sessions.Get(r)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		http.Error(w, "multipart form required (field: kubeconfig)", http.StatusBadRequest)
		return
	}
	file, _, err := r.FormFile("kubeconfig")
	if err != nil {
		http.Error(w, "missing file field: kubeconfig", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, "read upload: "+err.Error(), http.StatusBadRequest)
		return
	}
	// cluster name from the multipart form (defaults to "default") —
	// each upload is stored under its OWN name so multiple kubeconfigs
	// coexist; a new name adds a cluster, the same name replaces it.
	clusterName := r.FormValue("clusterName")
	if clusterName == "" {
		clusterName = "default"
	}
	// capture the previously stored kubeconfig BEFORE it is replaced —
	// an identical re-upload must not churn per-user state
	prevKc, _ := api.clusters.KubeconfigFor(sess.Username, clusterName)
	cl, err := api.clusters.Upload(r.Context(), sess.Username, clusterName, data)
	if err != nil {
		api.log.Warn("kubeconfig rejected", "user", sess.Username, "err", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Unchanged kubeconfig → keep EVERYTHING running: no headlamp pod
	// replacement (its deletion mid-load is what breaks an open map with
	// vite preload errors), no diagnostics teardown, declarations stay
	// (they were validated against the very same identity). Re-uploading
	// the same file after a session loss is a no-op.
	if bytes.Equal(prevKc, data) {
		api.log.Info("kubeconfig unchanged — per-user state kept", "user", sess.Username, "context", cl.ContextName)
		// a previous (pre-no-op) upload may have deleted the per-user
		// headlamp; bring it back without touching anything else
		spawnErr := ""
		if _, _, exists := locateUserHeadlamp(r.Context(), api.clusters, api.disc, api.platClient, api.toolNS, sess.Username); !exists {
			if _, err := api.spawnUserHeadlamp(r.Context(), sess); err != nil {
				spawnErr = err.Error()
				api.log.Warn("per-user headlamp respawn failed (unchanged upload)", "user", sess.Username, "err", err)
			} else {
				api.log.Info("per-user headlamp respawned (unchanged upload)", "user", sess.Username)
			}
		}
		writeJSON(w, map[string]any{"connected": true, "context": cl.ContextName, "server": cl.ServerURL,
			"access": cl.Access, "unchanged": true, "headlampSpawnError": spawnErr})
		return
	}
	// A new kubeconfig = a new identity: previously-declared namespaces
	// were validated against the OLD one — reset the user's view
	// completely (no stale map, no stale catalogue). The user
	// re-declares namespaces for this identity (enumerating identities
	// don't need to declare anything).
	api.clusters.ResetUserNamespaces(sess.Username)
	api.deleteUserHeadlamp(r.Context(), sess.Username)
	api.deleteUserDiagnostics(r.Context(), sess.Username) // old identity's logs must not leak into the new view
	// The map follows the user — attempt the spawn on EVERY changed
	// upload (not only for enumerating identities): the spawn is an
	// idempotent SSA apply that refreshes the MERGED kubeconfig and the
	// kubeconfig-hash annotation, so a newly uploaded cluster reaches
	// the running map instance automatically. Identities without patch
	// rights fall back to the existing instance (spawn failure is
	// non-fatal here).
	spawnErr := ""
	if _, err := api.spawnUserHeadlamp(r.Context(), sess); err != nil {
		spawnErr = err.Error()
		api.log.Warn("per-user headlamp spawn failed", "user", sess.Username, "err", err)
	} else {
		api.log.Info("per-user headlamp spawned/refreshed", "user", sess.Username)
	}
	// metrics: collect across the accessible namespace set
	go func() {
		nss := api.namespaceCandidatesFor(context.Background(), cl.Client, &sess)
		if _, _, err := api.spawnUserMetrics(context.Background(), sess, nss); err != nil {
			api.log.Warn("metrics spawn failed", "user", sess.Username, "err", err)
		}
	}()
	writeJSON(w, map[string]any{"connected": true, "context": cl.ContextName, "server": cl.ServerURL,
		"access": cl.Access, "headlampSpawnError": spawnErr})
}

// kubeconfigStatus handles GET /api/kubeconfig: what cluster is the user
// on, and what the identity can actually do there (empty portfolios get
// an explanation, not a mystery).
func (api *apiServer) kubeconfigStatus(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	allClusters := api.clusters.GetAll(sess.Username)
	if len(allClusters) > 0 {
		// build the clusters[] list (the multi-kubeconfig API the frontend
		// expects) and pick the first (sorted) as activeCluster (default)
		type clusterJSON struct {
			Name           string                    `json:"name"`
			Context        string                    `json:"context"`
			Server         string                    `json:"server"`
			Access         userclusters.AccessReport `json:"access"`
			Source         string                    `json:"source"`
			IsDefault      bool                      `json:"isDefault"`
			NamespaceScope []string                  `json:"namespaceScope,omitempty"`
			MetricsAddress string                    `json:"metricsAddress,omitempty"`
		}
		source := map[bool]string{true: "uploaded", false: "fallback"}[api.clusters.HasUploaded(sess.Username)]
		// sorted names for a stable order
		names := make([]string, 0, len(allClusters))
		for name := range allClusters {
			names = append(names, name)
		}
		sort.Strings(names)
		clusters := []clusterJSON{}
		for _, name := range names {
			uc := allClusters[name]
			cj := clusterJSON{
				Name: name, Context: uc.ContextName, Server: uc.ServerURL,
				Access: uc.Access, Source: source, IsDefault: name == names[0],
			}
			if !uc.Access.CanListNamespaces {
				list := api.clusters.UserNamespaces(sess.Username, name)
				if len(list) > 0 {
					cj.NamespaceScope = list
				}
				if a, ok := api.clusters.MetricsAddr(sess.Username, name); ok {
					cj.MetricsAddress = a
				}
			}
			clusters = append(clusters, cj)
		}
		// degraded negative verdict → re-probe in the background
		if !clusters[0].Access.CanListWorkloads && clusters[0].Access.Degraded {
			go func(user string) {
				if rep, ok := api.clusters.ReevaluateAccess(user); ok && rep.CanListWorkloads {
					api.log.Info("access probe self-healed", "user", user)
				}
			}(sess.Username)
		}
		writeJSON(w, map[string]any{
			"connected": true,
			"clusters":  clusters,
		})
		return
	}
	writeJSON(w, map[string]any{"connected": false})
}

func (api *apiServer) disconnectKubeconfig(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	if err := api.clusters.Remove(sess.Username, ""); err != nil && !errors.Is(err, os.ErrNotExist) {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	api.deleteUserHeadlamp(r.Context(), sess.Username)
	api.deleteUserMetrics(r.Context(), sess.Username)
	api.deleteUserDiagnostics(r.Context(), sess.Username)
	api.log.Info("kubeconfig removed", "user", sess.Username)
	writeJSON(w, map[string]bool{"ok": true})
}

// --- discovery + tools --------------------------------------------------------

// podHealthTotal: the result's total pod count (0 when unknown/Forbidden).
func podHealthTotal(r discovery.Result) int {
	if r.PodHealth == nil {
		return 0
	}
	return r.PodHealth.Total
}

// listNamespaces returns discovery results from the caller's uploaded
// cluster: every namespace their identity can list — cluster RBAC is the
// visibility gate. Without a kubeconfig: empty portfolio (the UI shows
// the connect-cluster prompt).
func (api *apiServer) listNamespaces(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	// Multi-kubeconfig model: probe across ALL of the user's clusters
	// simultaneously — every cluster's declared + discoverable namespaces
	// appear in the unified results list (no single "active" cluster).
	allClusters := api.clusters.GetAll(sess.Username)
	if len(allClusters) == 0 {
		writeJSON(w, []discovery.Result{})
		return
	}
	allNS := api.clusters.GetAllNamespaces(sess.Username)
	// Initialize as EMPTY SLICE (not nil) — if all clusters fail their
	// probe, the response must be `[]` (empty array), not `null`. A JSON
	// null makes the frontend's setResults(null) keep the 'Loading…'
	// state forever (results is typed as NamespaceResult[] | null).
	allResults := []discovery.Result{}
	seen := map[string]bool{} // dedup by ns name across clusters
	seenIdx := map[string]int{} // index into allResults for collision replacement
	// DETERMINISTIC order + per-cluster declared namespaces: the old flow
	// iterated the cluster map (random order in Go) and handed EVERY
	// cluster the UNION of all declared namespaces. A namespace that only
	// exists on cluster B (demonstrator on mosaic) was also probed by
	// cluster A's client — where it does not exist, the probe returned a
	// ProbeError/empty result — and the dedup-by-name kept whichever
	// cluster happened to iterate FIRST, so demonstrator flickered
	// between 13/19 pods and 0/0 across polls.
	cnames := make([]string, 0, len(allClusters))
	for name := range allClusters {
		cnames = append(cnames, name)
	}
	sort.Strings(cnames)
	// PARALLEL probes: the old sequential loop paid every cluster's
	// timeout in series — an unreachable mosaic cluster burned the full
	// 10s while the reachable test cluster's results waited behind it
	// (the Apps tab's ~10s "Loading…" phase). Probing concurrently bounds
	// the handler by the SLOWEST cluster, not the sum, and results are
	// merged in sorted cluster order so the response stays deterministic.
	type probeResult struct {
		name    string
		results []discovery.Result
	}
	probeCh := make(chan probeResult, len(cnames))
	for _, name := range cnames {
		go func(name string) {
			cl := allClusters[name].Client
			// THIS cluster's declared namespaces only — a namespace
			// declared on another cluster is that cluster's business
			nss := allNS[name]
			// Per-cluster timeout: one unreachable cluster must NOT hang
			// the entire discovery.
			probeCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			results, err := api.disc.Accessible(probeCtx, cl, nss)
			cancel()
			if err != nil {
				probeCh <- probeResult{name: name} // failed cluster contributes nothing
				return
			}
			probeCh <- probeResult{name: name, results: results}
		}(name)
	}
	byName := make(map[string][]discovery.Result, len(cnames))
	for range cnames {
		pr := <-probeCh
		byName[pr.name] = pr.results
	}
	for _, name := range cnames { // merge in sorted order — deterministic
		for _, r := range byName[name] {
			if dup := seen[r.Name]; dup {
				// Name collision across clusters: the sorted-first cluster's
				// result wins by default — but a Forbidden-empty probe (the
				// identity cannot see pods there) must NEVER mask a result
				// that actually has data (the same namespace name on another
				// cluster with real pods — the rook-ceph 0/0 bug).
				prevTotal := podHealthTotal(allResults[seenIdx[r.Name]])
				newTotal := podHealthTotal(r)
				if newTotal > prevTotal {
					allResults[seenIdx[r.Name]] = r
				}
				continue
			}
			seen[r.Name] = true
			seenIdx[r.Name] = len(allResults)
			allResults = append(allResults, r)
		}
	}
	writeJSON(w, allResults)
}

// namespaceCandidates lists the namespaces to scan for tools: cluster
// enumeration when permitted, config candidates otherwise.
func (api *apiServer) namespaceCandidates(ctx context.Context, cl ctrlclient.Client) []string {
	return api.namespaceCandidatesFor(ctx, cl, nil)
}

// namespaceCandidatesFor computes the scan set:
//   - identity can list namespaces → the cluster's enumeration + config
//     candidates (the operator's curated floors; RBAC still gates contents)
//   - identity CANNOT list namespaces → ONLY the user's manually-declared
//     namespaces. The platform config does NOT leak namespace names into
//     the user's view — visibility of a floor's existence is as
//     permission-gated as its contents (the user "declares" tool1-ns; the
//     platform never reveals a configured namespace on its own).
func (api *apiServer) namespaceCandidatesFor(ctx context.Context, cl ctrlclient.Client, sess *session.Session) []string {
	seen := map[string]bool{}
	var out []string
	var nss corev1.NamespaceList
	if err := cl.List(ctx, &nss); err == nil {
		for _, ns := range nss.Items {
			if strings.HasPrefix(ns.Name, "kube-") {
				continue
			}
			seen[ns.Name] = true
			out = append(out, ns.Name)
			// operator-curated namespaces ride along only when the
			// identity can enumerate (they are an ADDITION, not a leak)
		}
		for _, entry := range api.disc.Config().Namespaces {
			if !seen[entry.Name] {
				seen[entry.Name] = true
				out = append(out, entry.Name)
			}
		}
	} else if sess != nil {
		// restricted identity: strictly what the user declared — the
		// platform does not deduce/leak namespace existence
		for _, n := range api.clusters.UserNamespaces(sess.Username, "") {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// toolsStatus: which cluster tools are deployed in the user's cluster.
func (api *apiServer) toolsStatus(w http.ResponseWriter, r *http.Request) {
	// All cluster-touching calls in this handler (locateUserDiagnostics,
	// locateUserHeadlamp, namespace scans) go through a bounded context —
	// an unreachable cluster must not hang the status poll indefinitely.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	sess, _ := api.sessions.Get(r)
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
		return
	}
	status := map[string]any{"headlamp": map[string]any{"running": false}, "diagnostics": map[string]any{"running": false}}

	// per-user diagnostics stack: one Loki+Grafana covering ALL the
	// user's namespaces (spawned from the Diagnostics page)
	if ns, ready, found := locateUserDiagnostics(r.Context(), api.clusters, api.disc, api.platClient, api.toolNS, sess.Username); found {
		status["diagnostics"] = map[string]any{"running": ready, "namespace": ns, "perUser": true}
		if ready && !api.diagShippers.Running(sess.Username) {
			api.restartDiagShipper(sess, uc, ns) // lazy resume after restart
		}
	}

	// per-user metrics store + shipper: same lazy resume as diagnostics —
	// the shipper is an in-memory goroutine that dies with the server pod
	// while the store Deployment survives; spawn only happens on kubeconfig
	// upload or first declaration, so after a restart the Diagnostics tab
	// would stay in "metrics store isn't running yet" forever. Must run
	// BEFORE the headlamp early-return below.
	if !api.metricsShippers.Running(sess.Username) {
		nss := api.clusters.UserNamespaces(sess.Username, "")
		if len(nss) == 0 {
			nss = api.namespaceCandidatesFor(r.Context(), uc.Client, &sess)
		}
		if len(nss) > 0 {
			go func(user string) {
				if _, _, err := api.spawnUserMetrics(context.Background(), sess, nss); err != nil {
					api.log.Warn("metrics shipper resume failed", "user", user, "err", err)
				} else {
					api.log.Info("metrics shipper resumed", "user", user)
				}
			}(sess.Username)
		}
	}

	// per-user headlamp: the map follows the user's kubeconfig
	if ns, ready, exists := locateUserHeadlamp(r.Context(), api.clusters, api.disc, api.platClient, api.toolNS, sess.Username); exists {
		status["headlamp"] = map[string]any{"running": ready, "namespace": ns, "perUser": true}
		writeJSON(w, status) // the shared instance is irrelevant when a per-user one exists
		return
	}

	// scan candidates + the tool home namespace (headlamp deploys there
	// even when it is not in the user's own visibility — the platform owns
	// that namespace; a Forbidden scan of it is not an error, just absent).
	nss := api.namespaceCandidatesFor(r.Context(), uc.Client, &sess)
	if api.toolNS != "" {
		found := false
		for _, n := range nss {
			if n == api.toolNS {
				found = true
				break
			}
		}
		if !found {
			nss = append(nss, api.toolNS)
		}
	}
	for _, ns := range nss {
		scanClient := api.platformOrUserClient(sess, ns)
		var svcs corev1.ServiceList
		err := scanClient.List(r.Context(), &svcs, ctrlclient.InNamespace(ns), ctrlclient.MatchingLabels{
			providers.LabelManagedBy: "periscope",
			providers.LabelProvider:  "headlamp",
		})
		if err != nil || len(svcs.Items) == 0 {
			continue // forbidden or absent — either way: not running here
		}
		// headlamp precedence: the PLATFORM namespace wins — legacy
		// deployments in inspected namespaces are ignored (the tool
		// lives with the platform now).
		if api.toolNS != "" && ns != api.toolNS {
			if _, ok := status["headlamp"]; ok {
				if prev, _ := status["headlamp"].(map[string]any); prev != nil {
					if prevNs, _ := prev["namespace"].(string); prevNs == api.toolNS {
						continue
					}
				}
			}
		}
		status["headlamp"] = map[string]any{"running": true, "namespace": ns}
	}
	writeJSON(w, status)
}

// deployHeadlamp spawns the Headlamp tool into the caller's cluster.
func (api *apiServer) deployHeadlamp(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
		return
	}
	// Uploaded-kubeconfig callers deploy their PER-USER instance via the
	// placement ladder (platform ns → own ns → declared candidates): the
	// platform identity may be unable to deploy in its own namespace at
	// all (org RBAC), and the map follows the user's identity anyway.
	if api.clusters.HasUploaded(sess.Username) {
		// SPAWN FIRST, fall back to the existing instance. The spawn is an
		// idempotent SSA apply that ALSO refreshes the mounted kubeconfig
		// (merged multi-cluster) and stamps the kubeconfig-hash annotation
		// — so a newly uploaded cluster reaches the map automatically. An
		// early return on 'instance exists' (the old flow) skipped that
		// refresh: a kubeconfig uploaded after the initial deploy never
		// reached the running pod and the map prompted for an auth token
		// on the new context.
		ns, err := api.spawnUserHeadlamp(r.Context(), sess)
		if err != nil {
			// fall back: an instance placed earlier (possibly by an admin
			// identity) may still serve the map even when THIS identity
			// cannot update it
			if locNs, ready, exists := locateUserHeadlamp(r.Context(), api.clusters, api.disc, api.platClient, api.toolNS, sess.Username); exists {
				api.log.Warn("headlamp spawn failed — returning existing instance", "user", sess.Username, "ns", locNs, "ready", ready, "spawnErr", err)
				writeJSON(w, map[string]any{"running": ready, "namespace": locNs, "perUser": true})
				return
			}
			api.log.Warn("per-user headlamp spawn failed (deploy click)", "user", sess.Username, "err", err)
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		api.log.Info("per-user headlamp spawned/refreshed (deploy click)", "user", sess.Username, "ns", ns)
		writeJSON(w, map[string]any{"running": true, "namespace": ns, "perUser": true})
		return
	}
	var req struct {
		Namespace string `json:"namespace"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	// Cluster tools live with the PLATFORM (toolNS) — the requested
	// namespace only matters when no tool namespace is configured
	// (pre-platform dev flow). Empty body is fine then.
	ns := api.toolNS
	if ns == "" {
		ns = req.Namespace
	}
	if ns == "" {
		http.Error(w, "namespace required", http.StatusBadRequest)
		return
	}
	// The namespace must be accessible with the identity doing the deploy.
	// In the PLATFORM namespace (toolNS) the deploy runs as the platform's
	// own in-cluster identity, not the user's — the user never needs rights
	// there; the pod's SA does (granted via the chart's RBAC).
	if ns != api.toolNS {
		var probe corev1.ServiceList
		if err := uc.Client.List(r.Context(), &probe, ctrlclient.InNamespace(ns)); err != nil {
			api.log.Warn("grant-denied: headlamp deploy into inaccessible namespace",
				"user", sess.Username, "namespace", ns, "err", err)
			http.Error(w, "namespace not accessible with your credentials", http.StatusForbidden)
			return
		}
	}

	objs := headlamp.Build(ns)
	deployClient := uc.Client // user identity for inspected namespaces
	if ns == api.toolNS {
		deployClient = api.platClient // platform identity for its own namespace
	}
	if deployClient == nil {
		http.Error(w, "platform identity unavailable for namespace "+ns, http.StatusForbidden)
		return
	}
	forbidden := 0
	for _, o := range objs {
		typed, ok := o.(ctrlclient.Object)
		if !ok {
			continue
		}
		if err := api.applier.Apply(r.Context(), deployClient, typed); err != nil {
			// RBAC-limited identities may not create SA/RoleBindings: the
			// tool still deploys (with the pod's default SA view) — visible
			// degradation, logged. But EVERY component denied = NOTHING
			// deployed: report failure instead of a phantom success.
			if apierrors.IsForbidden(err) {
				forbidden++
				api.log.Warn("headlamp component denied by RBAC (continuing)",
					"namespace", ns, "object", o.GetName(), "err", err)
				continue
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if forbidden == len(objs) {
		http.Error(w, "headlamp deploy denied by RBAC in namespace "+ns+" — no component could be applied", http.StatusForbidden)
		return
	}
	api.log.Info("cluster tool deployed", "tool", "headlamp", "namespace", ns, "user", sess.Username)
	writeJSON(w, map[string]any{"running": true, "namespace": ns})
}

// undeployHeadlamp removes the tool (explicit delete — it has no owner).
func (api *apiServer) undeployHeadlamp(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
		return
	}
	ns := r.URL.Query().Get("namespace")
	if ns == "" {
		ns = api.toolNS
	}
	if ns == "" {
		http.Error(w, "namespace query param required", http.StatusBadRequest)
		return
	}
	for _, obj := range []ctrlclient.Object{
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name + "-view"}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name + "-view", Namespace: ns}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name, Namespace: ns}},
		&networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name, Namespace: ns}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name, Namespace: ns}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: headlamp.Name, Namespace: ns}},
	} {
		if err := uc.Client.Delete(r.Context(), obj); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	api.log.Info("cluster tool removed", "tool", "headlamp", "namespace", ns, "user", sess.Username)
	writeJSON(w, map[string]bool{"ok": true})
}

// --- per-user headlamp (the map follows the user's kubeconfig) -------------

// userToolName: deterministic per-user cluster-tool resource name.
func userToolName(base, user string) string {
	return base + "-" + strings.NewReplacer(".", "-", "_", "-", "@", "-").Replace(strings.ToLower(user))
}

// spawnUserHeadlamp deploys a headlamp instance dedicated to the session's
// user, running with THE USER's kubeconfig mounted as a secret — the map
// shows exactly what their credentials can see (no SA rolebindings needed).
// Deployed with the PLATFORM identity in the platform namespace.
func (api *apiServer) spawnUserHeadlamp(ctx context.Context, sess session.Session) (string, error) {
	// No guard on platform identity: the placement ladder deploys with the
	// USER's identity into their namespaces when the platform identity is
	// unavailable (local dev, org RBAC). A stored kubeconfig is required.
	// MERGED kubeconfig: headlamp gets every cluster the user uploaded, so
	// its cluster switcher offers all of them — a namespace declared on
	// the mosaic cluster is invisible in a headlamp that only knows the
	// test cluster's kubeconfig.
	kc, ok := api.clusters.MergedKubeconfig(sess.Username)
	if !ok {
		// fall back to the single (default) cluster kubeconfig
		kc, ok = api.clusters.KubeconfigFor(sess.Username, "")
	}
	if !ok {
		return "", fmt.Errorf("no kubeconfig stored for user")
	}
	kcHash := fmt.Sprintf("%x", sha256.Sum256(kc))
	base := headlamp.Name
	name := userToolName(base, sess.Username)
	labels := map[string]string{
		providers.LabelManagedBy:     "periscope",
		providers.LabelProvider:      "headlamp",
		"periscope.example.com/user": strings.TrimPrefix(userToolName("", sess.Username), "-"),
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name + "-kc", Namespace: api.toolNS, Labels: labels},
		StringData: map[string]string{"kubeconfig": string(kc)},
	}
	buildHeadlamp := func(ns string) (*appsv1.Deployment, *corev1.Service, *corev1.Secret) {
		baseURL := "/plugins/headlamp/" + ns
		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
			Spec: appsv1.DeploymentSpec{
				Replicas: int32Ptr(1),
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{
						// kubeconfig content hash → a changed kubeconfig (new
						// cluster uploaded) rolls the pod so headlamp re-reads it
						"periscope.io/kubeconfig-hash": kcHash,
					}},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
							Name:         "headlamp",
							Image:        headlamp.Image,
							Args:         []string{"-kubeconfig=/etc/headlamp/kubeconfig", "-base-url=" + baseURL},
							Ports:        []corev1.ContainerPort{{ContainerPort: headlamp.Port}},
							VolumeMounts: []corev1.VolumeMount{{Name: "kubeconfig", MountPath: "/etc/headlamp", ReadOnly: true}},
							ReadinessProbe: &corev1.Probe{
								ProbeHandler:        corev1.ProbeHandler{HTTPGet: &corev1.HTTPGetAction{Path: baseURL + "/", Port: intstr.IntOrString{IntVal: headlamp.Port}}},
								InitialDelaySeconds: 5, PeriodSeconds: 5,
							},
						}},
						Volumes: []corev1.Volume{{
							Name:         "kubeconfig",
							VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret.Name}},
						}},
						// the headlamp image declares a non-numeric USER
						// (org policy wants runAsNonRoot verified) — pin the
						// numeric uid so runAsNonRoot can be verified
						SecurityContext: &corev1.PodSecurityContext{
							RunAsNonRoot: boolPtr(true),
							RunAsUser:    int64Ptr(101),
							FSGroup:      int64Ptr(101),
						},
					},
				},
			},
		}
		svc := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
			Spec: corev1.ServiceSpec{
				Selector: labels,
				Ports:    []corev1.ServicePort{{Port: headlamp.Port, TargetPort: intstr.IntOrString{IntVal: headlamp.Port}}},
			},
		}
		sec := secret.DeepCopy()
		sec.Namespace = ns // the secret is defined with the default ns; rebind per target
		return dep, svc, sec
	}
	// Deploy with the platform identity first; identities without rights
	// in the platform namespace fall back to their OWN kubeconfig in the
	// first accessible candidate namespace (a per-user instance in a
	// namespace the user can write to — their keycard, their instance).
	uc, _ := api.clusters.Get(sess.Username, "")
	type target struct {
		ns string
		c  ctrlclient.Client
	}
	targets := []target{}
	if api.toolNS != "" && api.platClient != nil {
		targets = append(targets, target{ns: api.toolNS, c: api.platClient})
	}
	if uc != nil {
		if api.toolNS != "" {
			targets = append(targets, target{ns: api.toolNS, c: uc.Client})
		}
		seen := map[string]bool{}
		for _, c := range api.disc.Config().Namespaces {
			seen[c.Name] = true
			targets = append(targets, target{ns: c.Name, c: uc.Client})
		}
		// the user's DECLARED namespaces too: the config candidates may be
		// EMPTY (namespaces: []), and an existing instance usually lives in
		// a user-declared namespace (e.g. demo-data). Without this
		// the ladder stops after the forbidden toolNS targets and reports
		// "no accessible namespace" even though the user can patch their
		// own declared namespace (same gap locateUserHeadlamp had).
		// Each declared namespace is probed with ITS cluster's client.
		declNS := api.clusters.GetAllNamespaces(sess.Username)
		for clusterName, nss := range declNS {
			c, ok := api.clusters.Get(sess.Username, clusterName)
			if !ok {
				continue
			}
			for _, n := range nss {
				if seen[n] {
					continue
				}
				seen[n] = true
				targets = append(targets, target{ns: n, c: c.Client})
			}
		}
	}
	var lastErr error
	for _, t := range targets {
		// base-url is baked per target ns — it must match the proxy URL
		// segment the UI will use for this instance
		dep2, svc2, sec2 := buildHeadlamp(t.ns)
		applied := true
		for _, o := range []ctrlclient.Object{sec2, dep2, svc2} {
			if err := api.applier.Apply(ctx, t.c, o); err != nil {
				if apierrors.IsForbidden(err) {
					applied = false
					lastErr = fmt.Errorf("%s in ns %s as %s", err.Error(), t.ns, "user")
					break
				}
				return name, err
			}
		}
		if applied {
			api.log.Info("per-user headlamp spawned", "ns", t.ns)
			return t.ns, nil
		}
		api.log.Warn("per-user headlamp apply forbidden", "ns", t.ns, "err", lastErr)
	}
	return name, fmt.Errorf("no accessible namespace for per-user headlamp: %v", lastErr)
}

// deleteUserHeadlamp removes the per-user instance wherever it lives
// (platform namespace via the platform identity; user-spawned instances
// via the user's own identity).
func (api *apiServer) deleteUserHeadlamp(ctx context.Context, user string) {
	name := userToolName(headlamp.Name, user)
	del := func(c ctrlclient.Client, ns string) {
		for _, o := range []ctrlclient.Object{
			&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}},
			&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns}},
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name + "-kc", Namespace: ns}},
		} {
			if err := c.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) {
				api.log.Warn("per-user headlamp delete failed", "ns", ns, "name", name, "err", err)
			}
		}
	}
	if api.toolNS != "" && api.platClient != nil {
		del(api.platClient, api.toolNS)
	}
	if uc, ok := api.clusters.Get(user, ""); ok {
		candidates := []string{}
		for _, c := range api.disc.Config().Namespaces {
			candidates = append(candidates, c.Name)
		}
		for _, n := range api.clusters.UserNamespaces(user, "") {
			candidates = append(candidates, n)
		}
		seen := map[string]bool{}
		for _, ns := range candidates {
			if seen[ns] {
				continue
			}
			seen[ns] = true
			del(uc.Client, ns)
		}
	}
}

// locateUserHeadlamp finds the user's headlamp instance wherever it was
// spawned: the platform namespace first (platform identity), then the
// user-accessible candidate namespaces (user identity). Returns
// (namespace, ready, found).
func locateUserHeadlamp(ctx context.Context, clusters *userclusters.Registry, disc *discovery.Service, platClient ctrlclient.Client, toolNS string, user string) (string, bool, bool) {
	name := userToolName(headlamp.Name, user)
	// platform namespace, platform identity
	if toolNS != "" && platClient != nil {
		dep := &appsv1.Deployment{}
		if err := platClient.Get(ctx, ctrlclient.ObjectKey{Namespace: toolNS, Name: name}, dep); err == nil {
			return toolNS, dep.Status.ReadyReplicas > 0, true
		}
	}
	// user-accessible namespaces, user identity — per-namespace lookups:
	// restricted identities typically cannot list across all namespaces
	uc, ok := clusters.Get(user, "")
	if !ok {
		return "", false, false
	}
	// config candidates AND the user's declared namespaces: the headlamp
	// lives wherever it was spawned (typically a user-declared namespace
	// like demo-data) — the static config candidates may be
	// EMPTY (namespaces: []), in which case only the declared set makes
	// the instance findable (same pattern as locateUserDiagnostics).
	seen := map[string]bool{}
	nss := []string{}
	for _, c := range disc.Config().Namespaces {
		nss = append(nss, c.Name)
	}
	for _, n := range clusters.UserNamespaces(user, "") {
		nss = append(nss, n)
	}
	for _, ns := range nss {
		if seen[ns] {
			continue
		}
		seen[ns] = true
		dep := &appsv1.Deployment{}
		if err := uc.Client.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: name}, dep); err != nil {
			continue
		}
		return ns, dep.Status.ReadyReplicas > 0, true
	}
	return "", false, false
}

// userHeadlampStatus: is the per-user instance deployed & Ready?
func (api *apiServer) userHeadlampStatus(ctx context.Context, user string) (bool, bool) {
	_, ready, found := locateUserHeadlamp(ctx, api.clusters, api.disc, api.platClient, api.toolNS, user)
	return ready, found
}

// --- my namespaces (manual declaration for restricted identities) ---------
//
// A kubeconfig without cluster-wide `list namespaces` cannot be
// enumerated: Kubernetes offers no "list the namespaces I can access"
// API, and Periscope's config candidates may not cover the user's
// namespace. These endpoints let the user DECLARE their namespaces;
// each is validated against the cluster (SSAR list-pods) before being
// accepted, so the declared set is provably within the user's access.

func (api *apiServer) listMyNamespaces(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	// clusterName query param (optional): group the declared namespaces by
	// the cluster they belong to — the Apps tab renders one divider group
	// per cluster. Without the param, a flat sorted list (legacy shape).
	if r.URL.Query().Get("groupByCluster") == "true" {
		writeJSON(w, map[string]any{"byCluster": api.clusters.UserNamespacesByCluster(sess.Username)})
		return
	}
	writeJSON(w, map[string]any{"namespaces": api.clusters.UserNamespaces(sess.Username, "")})
}

// listClusterNamespaces returns the discoverable namespaces for a SPECIFIC
// cluster (identified by name) — used by the "Add Namespace" modal's
// dropdown when the cluster's identity can list namespaces cluster-wide.
func (api *apiServer) listClusterNamespaces(w http.ResponseWriter, r *http.Request, clusterName string) {
	// Bounded context: an unreachable cluster must not hang the namespace
	// list query indefinitely.
	nsCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(nsCtx)
	sess, _ := api.sessions.Get(r)
	uc, ok := api.clusters.Get(sess.Username, clusterName)
	if !ok {
		http.Error(w, "cluster not found", http.StatusNotFound)
		return
	}
	results, err := api.disc.Accessible(r.Context(), uc.Client, api.clusters.UserNamespaces(sess.Username, clusterName))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	names := make([]string, 0, len(results))
	for _, r := range results {
		if r.ProbeError == "" {
			names = append(names, r.Name)
		}
	}
	writeJSON(w, map[string]any{"namespaces": names, "canListNamespaces": uc.Access.CanListNamespaces})
}

func (api *apiServer) addMyNamespace(w http.ResponseWriter, r *http.Request) {
	// Bounded context: SSAR validation against an unreachable cluster
	// must not hang the response — 15s bounds the entire handler.
	nsCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	r = r.WithContext(nsCtx)
	sess, _ := api.sessions.Get(r)
	var req struct {
		Namespace   string `json:"namespace"`
		ClusterName string `json:"clusterName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Namespace == "" {
		http.Error(w, "namespace required", http.StatusBadRequest)
		return
	}
	if req.ClusterName == "" {
		req.ClusterName = "default"
	}
	uc, ok := api.clusters.Get(sess.Username, req.ClusterName)
	if !ok {
		http.Error(w, "cluster not found: "+req.ClusterName, http.StatusNotFound)
		return
	}
	accepted, rejected := api.clusters.SetUserNamespaces(r.Context(), sess.Username, []string{req.Namespace}, uc)
	api.log.Info("my-namespaces add", "user", sess.Username, "namespace", req.Namespace,
		"accepted", len(accepted), "rejected", len(rejected))
	// First validated namespace → post-acceptance setup (headlamp spawn,
	// metrics spawn, diagnostics refresh) runs ASYNCHRONOUSLY: deploying
	// to a user's cluster (especially a foreign/unreachable one) must
	// never block the HTTP response — the UI would hang on 'Validating…'
	// indefinitely while the controller client waits for an unreachable
	// API server.
	if len(accepted) > 0 {
		go func() {
			spawnErr := ""
			// ALWAYS attempt the spawn (not only when no instance exists):
			// the SSA apply is idempotent AND refreshes the merged kubeconfig
			// + kubeconfig-hash annotation — a stale instance (e.g. one that
			// survived an earlier delete because the identity lacks delete
			// rights) gets the current multi-cluster config this way. If the
			// apply fails (no patch rights), the existing instance still
			// serves; nothing is deleted.
			if _, err := api.spawnUserHeadlamp(context.Background(), sess); err != nil {
				spawnErr = err.Error()
				api.log.Warn("per-user headlamp spawn failed", "user", sess.Username, "err", err)
			} else {
				api.log.Info("per-user headlamp spawned/refreshed (declaration)", "user", sess.Username)
			}
			// metrics: spawn the store (first declaration) or widen the
			// running shipper's namespace scope
			cls, allNS := api.shipperClusterScope(sess.Username)
			mrefs := make([]metrics.ClusterRef, 0, len(cls))
			lrefs := make([]logstool.ClusterRef, 0, len(cls))
			for _, cl := range cls {
				nss := allNS[cl.Name]
				if len(nss) == 0 {
					continue
				}
				mrefs = append(mrefs, metrics.ClusterRef{Name: cl.Name, RestCfg: cl.RestConfig, Namespaces: nss})
				lrefs = append(lrefs, logstool.ClusterRef{Name: cl.Name, RestCfg: cl.RestConfig, Namespaces: nss})
			}
			union := api.clusters.UserNamespaces(sess.Username, "")
			if api.metricsShippers.Running(sess.Username) {
				api.metricsShippers.UpdateClusters(sess.Username, mrefs)
			} else {
				if _, _, err := api.spawnUserMetrics(context.Background(), sess, union); err != nil {
					api.log.Warn("metrics spawn failed", "user", sess.Username, "err", err)
				}
			}
			// diagnostics: widen the running shipper's scope live AND refresh
			// the running dashboard's provisioned namespace filter (it is
			// baked from the access list at provision time)
			if api.diagShippers.Running(sess.Username) {
				api.diagShippers.UpdateClusters(sess.Username, lrefs)
				api.refreshDiagDashboard(context.Background(), sess)
			}
			if spawnErr != "" {
				api.log.Info("post-declaration setup had spawn errors", "user", sess.Username, "err", spawnErr)
			}
		}()
	}
	writeJSON(w, map[string]any{"accepted": accepted, "rejected": rejected, "namespaces": api.clusters.UserNamespaces(sess.Username, ""),
		"headlampSpawnError": ""})
}

func (api *apiServer) removeMyNamespace(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	ns := r.URL.Query().Get("namespace")
	if ns == "" {
		http.Error(w, "namespace query param required", http.StatusBadRequest)
		return
	}
	api.clusters.RemoveUserNamespace(sess.Username, ns, r.URL.Query().Get("clusterName"))
	api.log.Info("my-namespaces remove", "user", sess.Username, "namespace", ns)
	writeJSON(w, map[string]any{"namespaces": api.clusters.UserNamespaces(sess.Username, "")})
}

// shipperClusterScope returns the per-cluster scope for a user's
// shippers: every connected cluster (sorted by name) paired with its
// DECLARED namespaces. Each shipper must probe each cluster with ITS
// clientset — a foreign namespace probed with the wrong cluster's
// client is invisible (403) or absent.
func (api *apiServer) shipperClusterScope(user string) ([]*userclusters.Cluster, map[string][]string) {
	cls := api.clusters.GetAll(user)
	allNS := api.clusters.GetAllNamespaces(user)
	names := make([]string, 0, len(cls))
	for name := range cls {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]*userclusters.Cluster, 0, len(names))
	for _, n := range names {
		out = append(out, cls[n])
	}
	return out, allNS
}

// spawnUserMetrics deploys the user's VictoriaMetrics store (platform
// identity) in a namespace the USER can services/proxy into (first
// declared; fallback candidates) and starts the shipper for their
// namespaces. The plugin address is derivable: <ns>/periscope-metrics-<user>.
func (api *apiServer) spawnUserMetrics(ctx context.Context, sess session.Session, namespaces []string) (ns, name string, err error) {
	if len(namespaces) == 0 {
		return "", "", fmt.Errorf("no namespaces declared/accessible — nothing to collect")
	}
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		return "", "", fmt.Errorf("no cluster connected")
	}
	// candidates the user can services/proxy into: declared first, then
	// the engine's scan set (firstProxyCapableNS verifies via SSAR)
	storeNS := api.firstProxyCapableNS(ctx, uc, namespaces)
	if storeNS == "" {
		return "", "", fmt.Errorf("no namespace with services/proxy access for the metrics store")
	}

	name = metrics.Name(sess.Username)
	objs, err := metrics.Build(storeNS, sess.Username)
	if err != nil {
		return storeNS, name, err
	}
	deployClient := api.deployClientFor(storeNS, uc)
	for _, o := range objs {
		typed, ok := o.(ctrlclient.Object)
		if !ok {
			continue
		}
		if err := api.applier.Apply(ctx, deployClient, typed); err != nil {
			return storeNS, name, err
		}
	}

	// the shipper runs AS THE USER across their namespaces — one ref per
	// cluster (each probed with its own clientset)
	dialer, _ := api.userRes(sess)
	if dialer == nil {
		return storeNS, name, fmt.Errorf("dialer unavailable")
	}
	cls, allNS := api.shipperClusterScope(sess.Username)
	refs := make([]metrics.ClusterRef, 0, len(cls))
	for _, cl := range cls {
		nss := allNS[cl.Name]
		if len(nss) == 0 {
			continue
		}
		refs = append(refs, metrics.ClusterRef{Name: cl.Name, RestCfg: cl.RestConfig, Namespaces: nss})
	}
	if len(refs) == 0 {
		// legacy fallback: flat scope on the first cluster (candidates)
		refs = []metrics.ClusterRef{{Name: "default", RestCfg: uc.RestConfig, Namespaces: namespaces}}
	}
	go func() {
		sh := &metrics.Shipper{
			User:     sess.Username,
			Clusters: refs,
			StoreNs:    storeNS,
			StoreName:  name,
			Dialer:     dialer.(proxy.Dialer),
			Stop:       make(chan struct{}),
			Logf:       func(level, msg string, a ...any) { api.log.Info(msg, a...) },
		}
		api.metricsShippers.Start(sh)
	}()
	api.clusters.SetMetricsAddr(sess.Username, "default", storeNS+"/"+name)
	api.log.Info("metrics store + shipper started", "user", sess.Username, "ns", storeNS, "store", name)
	return storeNS, name, nil
}

// deployClientFor: the identity that deploys a per-user tool into ns. Periscope's own
// account only in its own namespace (toolNS); anywhere else the user's identity, so the
// user's cluster RBAC stays the gate and the platform needs no rights in user namespaces.
// Local/dev mode has no platform account: always the user's.
func (api *apiServer) deployClientFor(ns string, uc *userclusters.Cluster) ctrlclient.Client {
	if api.platClient != nil && ns == api.toolNS {
		return api.platClient
	}
	return uc.Client
}

// probeServicesProxy: SSAR — may the identity proxy to services in ns?
func (api *apiServer) probeServicesProxy(ctx context.Context, uc *userclusters.Cluster, ns string) bool {
	kcs, err := clientauthn.NewForConfig(uc.RestConfig)
	if err != nil {
		return false
	}
	sar := &authzv1.SelfSubjectAccessReview{
		Spec: authzv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authzv1.ResourceAttributes{
				Namespace: ns,
				Verb:      "create",
				Resource:  "services/proxy",
			},
		},
	}
	out, err := kcs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, sar, metav1.CreateOptions{})
	return err == nil && out.Status.Allowed
}

// deleteUserMetrics removes the store + stops the shipper.
func (api *apiServer) deleteUserMetrics(ctx context.Context, user string) {
	api.metricsShippers.StopAll(user)
	name := metrics.Name(user)
	for _, c := range []ctrlclient.Client{api.platClient} {
		if c == nil {
			continue
		}
		for _, o := range []ctrlclient.Object{
			&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name}},
			&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: name}},
		} {
			// namespace unknown — try both platform + user candidates
			_ = o
		}
	}
	// the store's namespace is recorded on the pod's labels; simpler:
	// delete wherever the plugin address pointed (recorded at spawn)
	// — the platform identity deletes in the platform ns + candidates
	if api.toolNS != "" && api.platClient != nil {
		api.deleteNsObject(ctx, api.platClient, api.toolNS, name, &appsv1.Deployment{})
		api.deleteNsObject(ctx, api.platClient, api.toolNS, name, &corev1.Service{})
	}
	if uc, ok := api.clusters.Get(user, ""); ok {
		for _, c := range api.disc.Config().Namespaces {
			api.deleteNsObject(ctx, uc.Client, c.Name, name, &appsv1.Deployment{})
			api.deleteNsObject(ctx, uc.Client, c.Name, name, &corev1.Service{})
		}
		for _, n := range api.clusters.UserNamespaces(user, "") {
			api.deleteNsObject(ctx, uc.Client, n, name, &appsv1.Deployment{})
			api.deleteNsObject(ctx, uc.Client, n, name, &corev1.Service{})
		}
	}
}

// deleteNsObject deletes a named object in a namespace, ignoring NotFound/Forbidden.
func (api *apiServer) deleteNsObject(ctx context.Context, c ctrlclient.Client, ns, name string, obj ctrlclient.Object) {
	o, _ := obj.(ctrlclient.Object)
	if o == nil {
		return
	}
	o = obj.DeepCopyObject().(ctrlclient.Object)
	o.SetNamespace(ns)
	o.SetName(name)
	if err := c.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		api.log.Warn("delete failed", "ns", ns, "name", name, "err", err)
	}
}

// --- per-user diagnostics stack (Loki + Grafana for ALL the user's ns) ----
//
// One stack per USER covering every namespace their identity can read
// (docs/diagnostics-design.md, Option B): the shipper streams pods/log
// AS THE USER across their namespaces into their own Loki; the store is
// reachable only through that user's services/proxy rights. A3 by
// construction — no shared store, no tenant-header rewriting.

// firstProxyCapableNS returns the first namespace (declared first, then
// config candidates) the identity can services/proxy into — the home
// for per-user tool stores (metrics, diagnostics).
func (api *apiServer) firstProxyCapableNS(ctx context.Context, uc *userclusters.Cluster, namespaces []string) string {
	cands := append([]string{}, namespaces...)
	// config candidates are the platform's curated floors — usable by the
	// user's own identity in every shape (previously gated on platClient,
	// which silently dropped them in dev mode)
	for _, c := range api.disc.Config().Namespaces {
		cands = append(cands, c.Name)
	}
	for _, ns := range cands {
		if ns == "" {
			continue
		}
		if api.probeServicesProxy(ctx, uc, ns) {
			return ns
		}
	}
	return ""
}

// deployDiagnostics spawns the per-user stack and starts the
// multi-namespace shipper. Explicit click from the Diagnostics page.
func (api *apiServer) deployDiagnostics(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		http.Error(w, "no cluster connected — upload a kubeconfig first", http.StatusPreconditionRequired)
		return
	}
	namespaces := api.clusters.UserNamespaces(sess.Username, "")
	if len(namespaces) == 0 {
		namespaces = api.namespaceCandidatesFor(r.Context(), uc.Client, &sess)
	}
	if len(namespaces) == 0 {
		http.Error(w, "no namespaces accessible — nothing to collect logs from", http.StatusPreconditionRequired)
		return
	}
	stackNS := api.firstProxyCapableNS(r.Context(), uc, namespaces)
	if stackNS == "" {
		http.Error(w, "no namespace with services/proxy access for the diagnostics stack", http.StatusPreconditionFailed)
		return
	}
	// Deployment shape (docs/diagnostics-design.md, middle path):
	//   shared  — same-cluster identity + platform identity available:
	//             ONE multitenant Loki in the platform namespace; the
	//             user gets a per-user Grafana with their tenant header.
	//   per-user — foreign-cluster BYO kubeconfig or local dev: their own
	//             complete stack on their own cluster. Also the fallback
	//             when neither the platform identity nor the deploying
	//             user may write the platform namespace (org RBAC varies).
	shared := api.diagSharedMode(uc)
	var lokiNS, lokiName, tenantID string
	var pushDialer proxy.Dialer
	var grafanaObjs []metav1.Object
	if shared {
		// ensure the shared store: platform identity first; the org's
		// pre-created SA may have no self-namespace rights — fall back
		// to the deploying user's identity; then to a per-user stack.
		sharedOK, lastSharedErr := false, error(nil)
		for _, c := range []ctrlclient.Client{api.platClient, uc.Client} {
			if c == nil {
				continue
			}
			err := api.applySharedDiagLoki(r.Context(), c)
			if err == nil {
				sharedOK = true
				break
			}
			if apierrors.IsForbidden(err) {
				lastSharedErr = err
				continue
			}
			http.Error(w, "shared diagnostics Loki deploy failed: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if !sharedOK {
			api.log.Warn("diagnostics: shared Loki not deployable — per-user stack fallback",
				"user", sess.Username, "err", lastSharedErr)
			shared = false
		} else {
			// tenant: server-side store (no in-cluster RBAC involved)
			tid, err := api.tenants.Get(sess.Username)
			if err != nil {
				http.Error(w, "tenant provisioning failed: "+err.Error(), http.StatusInternalServerError)
				return
			}
			tenantID = tid
			lokiNS, lokiName = api.toolNS, diagnostics.SharedLokiName
			pushDialer = proxy.ClusterDialer{} // in-cluster: the server pushes to the shared store itself
		}
	}
	if !shared {
		// per-user Loki, deployed with the USER's identity on THEIR cluster
		// (the platform identity cannot reach a foreign cluster)
		for _, o := range diagnostics.BuildLokiForUser(stackNS, sess.Username) {
			if typed, ok := o.(ctrlclient.Object); ok {
				if err := api.applier.Apply(r.Context(), uc.Client, typed); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
			}
		}
		tid, err := api.tenants.Get(sess.Username)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		tenantID, lokiNS, lokiName = tid, stackNS, diagnostics.LokiName(sess.Username)
		dialer, _ := api.userRes(sess)
		if dialer == nil {
			http.Error(w, "dialer unavailable", http.StatusInternalServerError)
			return
		}
		pushDialer = dialer
	}
	// Grafana: the user-proxiable placement, platform identity first (its
	// own namespace) with the user's identity as the fallback
	grafanaObjs = diagnostics.BuildGrafana(stackNS, sess.Username, diagnostics.LokiServiceURL(lokiNS, lokiName), tenantID, namespaces)
	deployClients := []ctrlclient.Client{}
	if api.platClient != nil {
		deployClients = append(deployClients, api.platClient)
	}
	deployClients = append(deployClients, uc.Client)
	var lastErr error
	deployed := false
	for _, c := range deployClients {
		ok := true
		for _, o := range grafanaObjs {
			typed, ok2 := o.(ctrlclient.Object)
			if !ok2 {
				continue
			}
			if err := api.applier.Apply(r.Context(), c, typed); err != nil {
				if apierrors.IsForbidden(err) {
					ok = false
					lastErr = err
					break
				}
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		if ok {
			deployed = true
			break
		}
	}
	if !deployed {
		http.Error(w, "diagnostics stack deploy denied: "+lastErr.Error(), http.StatusForbidden)
		return
	}
	// shipper: streams pods/log AS THE USER across ALL their namespaces,
	// pushing into the store under the user's tenant
	api.diagShippers.SetStackNS(sess.Username, stackNS)
	api.diagShippers.Start(&logstool.Shipper{
		User:             sess.Username,
		Namespaces:       namespaces,
		RestCfg:          uc.RestConfig,
		Dialer:           pushDialer,
		LokiSvcNamespace: lokiNS,
		LokiSvcName:      lokiName,
		LokiSvcPort:      diagnostics.LokiPort,
		TenantID:         tenantID,
		Stop:             make(chan struct{}),
		Logf: func(level, msg string, args ...any) {
			api.log.Warn("diagnostics shipper: "+msg, args...)
		},
	})
	mode := "per-user stack"
	if shared {
		mode = "shared multitenant Loki + per-user Grafana"
	}
	api.log.Info("diagnostics deployed", "user", sess.Username, "grafanaNS", stackNS, "loki", lokiNS+"/"+lokiName, "mode", mode, "namespaces", len(namespaces))
	writeJSON(w, map[string]any{"running": true, "namespace": stackNS})
}

// undeployDiagnostics removes the stack + stops the shipper (explicit).
func (api *apiServer) undeployDiagnostics(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	api.deleteUserDiagnostics(r.Context(), sess.Username)
	api.log.Info("diagnostics removed", "user", sess.Username)
	writeJSON(w, map[string]bool{"ok": true})
}

// diagSharedMode: does this user's diagnostics deployment shape use the
// SHARED multitenant Loki (platform namespace)? True when the server
// runs in-cluster (platform identity available) and the user's
// kubeconfig targets the same cluster — a foreign-cluster kubeconfig
// gets its own complete stack, which the shared store could never serve.
// Same-cluster is detected by TRUSTED CA, not server URL: the org
// kubeconfig points at the external endpoint (e.g. https://<cluster-ip>:6443) while the
// in-cluster config uses the kubernetes service (10.96.0.1:443) — same
// API server, same CA, different host.
func (api *apiServer) diagSharedMode(uc *userclusters.Cluster) bool {
	return api.platClient != nil && api.toolNS != "" && sameClusterCA(uc.RestConfig)
}

// sameClusterCA reports whether the kubeconfig trusts the same CA as the
// in-cluster identity (i.e. it is the same cluster).
func sameClusterCA(rc *rest.Config) bool {
	inCfg, err := rest.InClusterConfig()
	if err != nil {
		return false
	}
	a, b := caBytes(rc), caBytes(inCfg)
	if len(a) == 0 || len(b) == 0 {
		return false // no CA (insecure-skip-tls etc.) — cannot confirm
	}
	return bytes.Equal(a, b)
}

func caBytes(rc *rest.Config) []byte {
	if len(rc.TLSClientConfig.CAData) > 0 {
		return rc.TLSClientConfig.CAData
	}
	if rc.TLSClientConfig.CAFile != "" {
		if b, err := os.ReadFile(rc.TLSClientConfig.CAFile); err == nil {
			return b
		}
	}
	return nil
}

// applySharedDiagLoki applies the shared multitenant Loki objects with
// the given client (platform identity first; the deploying user's
// identity as fallback — the org's pre-created SA has no self-namespace
// rights). Idempotent (SSA); the store is never removed by undeploys.
func (api *apiServer) applySharedDiagLoki(ctx context.Context, c ctrlclient.Client) error {
	for _, o := range diagnostics.BuildLoki(api.toolNS) {
		typed, ok := o.(ctrlclient.Object)
		if !ok {
			continue
		}
		if err := api.applier.Apply(ctx, c, typed); err != nil {
			return err
		}
	}
	return nil
}

// deleteUserDiagnostics stops the shipper and removes the user's
// resources. SHARED mode: only the per-user Grafana is load-bearing (the
// shared Loki is platform infrastructure; the tenant entry is kept for
// re-deploys). The per-user Loki name is attempted in BOTH shapes: a
// kubeconfig change can flip the mode between deploy and delete, and the
// previous shape's store must never be orphaned (NotFound = no-op).
func (api *apiServer) deleteUserDiagnostics(ctx context.Context, user string) {
	api.diagShippers.StopAll(user)
	names := []string{diagnostics.GrafanaName(user), diagnostics.LokiName(user)}
	del := func(c ctrlclient.Client, ns string) {
		for _, name := range names {
			api.deleteNsObject(ctx, c, ns, name, &appsv1.Deployment{})
			api.deleteNsObject(ctx, c, ns, name, &corev1.Service{})
			api.deleteNsObject(ctx, c, ns, name, &corev1.ConfigMap{})
		}
	}
	if api.toolNS != "" && api.platClient != nil {
		del(api.platClient, api.toolNS)
	}
	if uc, ok := api.clusters.Get(user, ""); ok {
		seen := map[string]bool{}
		for _, c := range api.disc.Config().Namespaces {
			seen[c.Name] = true
		}
		for _, n := range api.clusters.UserNamespaces(user, "") {
			seen[n] = true
		}
		for ns := range seen {
			del(uc.Client, ns)
		}
	}
}

// refreshDiagDashboard re-provisions a RUNNING diagnostics Grafana with
// the user's current namespace list and restarts its pod so the new
// filter takes effect (provisioning happens at pod start). Non-fatal:
// failures are logged — the filter also catches up at the next deploy.
func (api *apiServer) refreshDiagDashboard(ctx context.Context, sess session.Session) {
	uc, ok := api.clusters.Get(sess.Username, "")
	if !ok {
		return
	}
	// Prefer the manager's recorded stack namespace (set at deploy/resume):
	// locateUserDiagnostics scans candidates in order and could find a
	// STALE stack from a previous kubeconfig/identity in an earlier
	// candidate namespace.
	stackNS := api.diagShippers.StackNS(sess.Username)
	if stackNS != "" {
		var dep appsv1.Deployment
		uc0, ok0 := api.clusters.Get(sess.Username, "")
		if ok0 {
			if err := uc0.Client.Get(ctx, ctrlclient.ObjectKey{Namespace: stackNS, Name: diagnostics.GrafanaName(sess.Username)}, &dep); err != nil {
				stackNS = "" // recorded ns is stale — fall back to the scan
			}
		} else {
			stackNS = ""
		}
	}
	if stackNS == "" {
		ns, _, found := locateUserDiagnostics(ctx, api.clusters, api.disc, api.platClient, api.toolNS, sess.Username)
		if !found {
			return
		}
		stackNS = ns
	}
	namespaces := api.clusters.UserNamespaces(sess.Username, "")
	if len(namespaces) == 0 {
		return
	}
	// store target + tenant: the RUNNING shipper's Loki is the source of
	// truth (the deploy-time mode can fall back to per-user; re-deriving
	// from diagSharedMode alone pointed Grafana at the empty shared store).
	lokiNS, lokiName := stackNS, diagnostics.LokiName(sess.Username)
	if sns, sname, ok := api.diagShippers.LokiTarget(sess.Username); ok {
		lokiNS, lokiName = sns, sname
	} else if api.diagSharedMode(uc) {
		lokiNS, lokiName = api.toolNS, diagnostics.SharedLokiName
	}
	tenantID, err := api.tenants.Get(sess.Username)
	if err != nil {
		api.log.Warn("diagnostics dashboard refresh: tenant unavailable", "user", sess.Username, "err", err)
		return
	}
	objs := diagnostics.BuildGrafana(stackNS, sess.Username, diagnostics.LokiServiceURL(lokiNS, lokiName), tenantID, namespaces)
	// the Grafana pod's exact label set (diagnostics.Labels + admin-ui)
	labels := diagnostics.Labels(sess.Username)
	labels[providers.LabelCompanion] = "admin-ui"
	for _, c := range []ctrlclient.Client{api.platClient, uc.Client} {
		if c == nil {
			continue
		}
		applied := true
		var applyErr error
		for _, o := range objs {
			typed, ok2 := o.(ctrlclient.Object)
			if !ok2 {
				continue
			}
			if err := api.applier.Apply(ctx, c, typed); err != nil {
				if apierrors.IsForbidden(err) {
					applyErr = err
					applied = false
					break
				}
				api.log.Warn("diagnostics dashboard refresh failed", "user", sess.Username, "err", err)
				return
			}
		}
		if !applied {
			api.log.Warn("diagnostics dashboard refresh: apply forbidden", "user", sess.Username, "err", applyErr)
			continue
		}
		// restart the Grafana pod so provisioning picks up the new CM
		pods := &corev1.PodList{}
		if err := c.List(ctx, pods, ctrlclient.InNamespace(stackNS), ctrlclient.MatchingLabels(labels)); err != nil {
			break
		}
		for i := range pods.Items {
			p := pods.Items[i].DeepCopy()
			if err := c.Delete(ctx, p); err != nil && !apierrors.IsNotFound(err) {
				api.log.Warn("diagnostics dashboard refresh: pod restart failed", "pod", p.Name, "err", err)
			}
		}
		api.log.Info("diagnostics dashboard refreshed", "user", sess.Username, "namespaces", len(namespaces))
		return
	}
	api.log.Warn("diagnostics dashboard refresh: not permitted with available identities", "user", sess.Username)
}

// locateUserDiagnostics finds the user's stack wherever it was spawned:
// the platform namespace first (platform identity), then the
// user-accessible candidate namespaces (user identity). Returns
// (namespace, ready, found).
func locateUserDiagnostics(ctx context.Context, clusters *userclusters.Registry, disc *discovery.Service, platClient ctrlclient.Client, toolNS string, user string) (string, bool, bool) {
	name := diagnostics.GrafanaName(user)
	if toolNS != "" && platClient != nil {
		dep := &appsv1.Deployment{}
		if err := platClient.Get(ctx, ctrlclient.ObjectKey{Namespace: toolNS, Name: name}, dep); err == nil {
			return toolNS, dep.Status.ReadyReplicas > 0, true
		}
	}
	uc, ok := clusters.Get(user, "")
	if !ok {
		return "", false, false
	}
	seen := map[string]bool{}
	nss := []string{}
	for _, c := range disc.Config().Namespaces {
		nss = append(nss, c.Name)
	}
	for _, n := range clusters.UserNamespaces(user, "") {
		nss = append(nss, n)
	}
	for _, ns := range nss {
		if seen[ns] {
			continue
		}
		seen[ns] = true
		dep := &appsv1.Deployment{}
		if err := uc.Client.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: name}, dep); err != nil {
			continue
		}
		return ns, dep.Status.ReadyReplicas > 0, true
	}
	return "", false, false
}

// restartDiagShipper resumes the multi-namespace shipper after a server
// restart (the Grafana is cluster state; the shipper is ours). The
// deployment shape is recomputed: shared mode re-ensures the shared
// Loki + tenant before resuming.
func (api *apiServer) restartDiagShipper(sess session.Session, uc *userclusters.Cluster, stackNS string) {
	if api.diagShippers.Running(sess.Username) {
		return
	}
	cls, allNS := api.shipperClusterScope(sess.Username)
	refs := make([]logstool.ClusterRef, 0, len(cls))
	for _, cl := range cls {
		nss := allNS[cl.Name]
		if len(nss) == 0 {
			continue
		}
		refs = append(refs, logstool.ClusterRef{Name: cl.Name, RestCfg: cl.RestConfig, Namespaces: nss})
	}
	if len(refs) == 0 {
		// legacy fallback: flat scope on the first cluster
		nss := api.clusters.UserNamespaces(sess.Username, "")
		if len(nss) == 0 {
			nss = api.namespaceCandidatesFor(context.Background(), uc.Client, &sess)
		}
		refs = []logstool.ClusterRef{{Name: "default", RestCfg: uc.RestConfig, Namespaces: nss}}
	}
	var lokiNS, lokiName, tenantID string
	var pushDialer proxy.Dialer
	// The running shipper's target wins (see LokiTarget): re-deriving the
	// mode here could flip a per-user stack back to the shared store.
	if sns, sname, ok := api.diagShippers.LokiTarget(sess.Username); ok {
		tid, err := api.tenants.Get(sess.Username)
		if err == nil {
			tenantID, lokiNS, lokiName = tid, sns, sname
			if sns == api.toolNS && sname == diagnostics.SharedLokiName {
				pushDialer = proxy.ClusterDialer{}
			} else {
				dialer, _ := api.userRes(sess)
				if dialer == nil {
					return
				}
				pushDialer = dialer
			}
		}
	}
	if pushDialer == nil && api.diagSharedMode(uc) {
		// same client ladder as deploy: platform identity, then the user
		sharedOK := false
		for _, c := range []ctrlclient.Client{api.platClient, uc.Client} {
			if c == nil {
				continue
			}
			if err := api.applySharedDiagLoki(context.Background(), c); err == nil {
				sharedOK = true
				break
			}
		}
		if sharedOK {
			tid, err := api.tenants.Get(sess.Username)
			if err == nil {
				tenantID, lokiNS, lokiName = tid, api.toolNS, diagnostics.SharedLokiName
				pushDialer = proxy.ClusterDialer{}
			}
		}
	}
	if pushDialer == nil {
		// per-user resume: their own store on their own cluster
		tid, err := api.tenants.Get(sess.Username)
		if err != nil {
			api.log.Warn("diagnostics resume: tenant failed", "user", sess.Username, "err", err)
			return
		}
		tenantID, lokiNS, lokiName = tid, stackNS, diagnostics.LokiName(sess.Username)
		dialer, _ := api.userRes(sess)
		if dialer == nil {
			return
		}
		pushDialer = dialer
	}
	api.diagShippers.SetStackNS(sess.Username, stackNS)
	api.diagShippers.Start(&logstool.Shipper{
		User:             sess.Username,
		Clusters:         refs,
		Dialer:           pushDialer,
		LokiSvcNamespace: lokiNS,
		LokiSvcName:      lokiName,
		LokiSvcPort:      diagnostics.LokiPort,
		TenantID:         tenantID,
		Stop:             make(chan struct{}),
		Logf: func(level, msg string, args ...any) {
			api.log.Warn("diagnostics shipper: "+msg, args...)
		},
	})
	api.log.Info("diagnostics shipper resumed", "user", sess.Username, "grafanaNS", stackNS, "loki", lokiNS+"/"+lokiName)
}

// --- cluster-tool tokens (server-side; never exposed to the browser) ----------

// toolToken mints a ServiceAccount token for a deployed cluster tool via
// the TokenRequest API, using the USER's own kubeconfig (needs
// create serviceaccounts/token). Cached until near-expiry. Empty string
// + error means: not permitted → tools keep their manual flow (logged).
func (api *apiServer) toolToken(ctx context.Context, sess session.Session, namespace, saName string) (string, error) {
	key := sess.Username + "/" + namespace
	api.tokMu.Lock()
	if e, ok := api.tokCache[key]; ok && time.Until(e.expiresAt) > 5*time.Minute {
		t := e.token
		api.tokMu.Unlock()
		return t, nil
	}
	api.tokMu.Unlock()

	// Tool tokens in the PLATFORM namespace are minted with the platform's
	// own identity (the tool SA belongs to the platform; users have no
	// rights there by design). Tokens in inspected namespaces ride the
	// user's kubeconfig.
	cfg := (*rest.Config)(nil)
	if api.toolNS != "" && namespace == api.toolNS {
		if api.platRest == nil {
			return "", fmt.Errorf("platform identity unavailable for namespace %s", namespace)
		}
		cfg = api.platRest
	} else {
		uc, ok := api.clusters.Get(sess.Username, "")
		if !ok {
			return "", fmt.Errorf("no cluster connected")
		}
		cfg = uc.RestConfig
	}
	kcs, err := clientauthn.NewForConfig(cfg)
	if err != nil {
		return "", err
	}
	treq := &authnv1.TokenRequest{
		Spec: authnv1.TokenRequestSpec{
			ExpirationSeconds: int64Ptr(86400), // 24h; refreshed after expiry
		},
	}
	out, err := kcs.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, saName, treq, metav1.CreateOptions{})
	if err != nil {
		return "", err
	}
	api.tokMu.Lock()
	api.tokCache[key] = tokEntry{token: out.Status.Token, expiresAt: time.Now().Add(24 * time.Hour)}
	api.tokMu.Unlock()
	api.log.Info("tool token minted", "user", sess.Username, "namespace", namespace, "sa", saName)
	return out.Status.Token, nil
}

// platformOrUserClient: for platform-namespace operations, prefer the
// platform identity; when it lacks rights there (grant pending), fall back
// to the user's kubeconfig — pedro-class identities hold CRUD in ns
// periscope by design (they deploy the platform itself).
func (api *apiServer) platformOrUserClient(sess session.Session, ns string) ctrlclient.Client {
	if ns == api.toolNS && api.platClient != nil {
		return api.platClient
	}
	if uc, ok := api.clusters.Get(sess.Username, ""); ok {
		return uc.Client
	}
	return api.platClient
}

// userHeadlampFinder routes the headlamp provider to the session user's
// own instance (running with their kubeconfig); other providers fall back
// to the standard discovery chain.
type userToolFinder struct {
	clusters *userclusters.Registry
	disc     *discovery.Service
	plat     ctrlclient.Client
	toolNS   string
	user     string
	fallback proxy.CompanionFinder
}

func apiToolExists(ctx context.Context, c ctrlclient.Client, ns, name string) (corev1.Service, bool) {
	var svc corev1.Service
	if err := c.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: name}, &svc); err != nil {
		return svc, false
	}
	return svc, true
}

func (f *userToolFinder) FindCompanion(ctx context.Context, namespace, provider string) (string, string, int32, bool, error) {
	if provider == "headlamp" {
		if ns, ready, found := locateUserHeadlamp(ctx, f.clusters, f.disc, f.plat, f.toolNS, f.user); found {
			if !ready {
				return "", "", 0, false, fmt.Errorf("headlamp instance for %s is not ready yet", f.user)
			}
			var svc corev1.Service
			if err := f.plat.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: userToolName(headlamp.Name, f.user)}, &svc); err == nil {
				return ns, userToolName(headlamp.Name, f.user), svc.Spec.Ports[0].Port, true, nil
			}
			if uc, ok := f.clusters.Get(f.user, ""); ok {
				if err := uc.Client.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: userToolName(headlamp.Name, f.user)}, &svc); err == nil {
					return ns, userToolName(headlamp.Name, f.user), svc.Spec.Ports[0].Port, true, nil
				}
			}
		}
	}
	if provider == diagnostics.ProviderType {
		// the per-user Grafana of the diagnostics stack (user-verified:
		// the service NAME embeds the user, so no cross-user routing)
		if ns, ready, found := locateUserDiagnostics(ctx, f.clusters, f.disc, f.plat, f.toolNS, f.user); found {
			if !ready {
				return "", "", 0, false, fmt.Errorf("diagnostics stack for %s is not ready yet", f.user)
			}
			var svc corev1.Service
			if err := f.plat.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: diagnostics.GrafanaName(f.user)}, &svc); err == nil && len(svc.Spec.Ports) > 0 {
				return ns, diagnostics.GrafanaName(f.user), svc.Spec.Ports[0].Port, true, nil
			}
			if uc, ok := f.clusters.Get(f.user, ""); ok {
				if err := uc.Client.Get(ctx, ctrlclient.ObjectKey{Namespace: ns, Name: diagnostics.GrafanaName(f.user)}, &svc); err == nil && len(svc.Spec.Ports) > 0 {
					return ns, diagnostics.GrafanaName(f.user), svc.Spec.Ports[0].Port, true, nil
				}
			}
		}
	}
	return f.fallback.FindCompanion(ctx, namespace, provider)
}

// slogLogger adapts slog to the manifests.Logger interface.
type slogLogger struct{ l *slog.Logger }

func (s slogLogger) Info(msg string, args ...any) { s.l.Info(msg, args...) }
func (s slogLogger) Warn(msg string, args ...any) { s.l.Warn(msg, args...) }

func int64Ptr(i int64) *int64 { return &i }
func int32Ptr(i int32) *int32 { return &i }
func boolPtr(b bool) *bool    { return &b }

// cookieInjectorFor returns the per-request upstream cookie injector (A4's
// header-injection pattern, cookie flavour): for Headlamp, a token minted
// for the tool's ServiceAccount, in Headlamp's own cookie convention
// (headlamp-auth-<sanitized-cluster>.<chunk>; the in-cluster cluster name
// is "main"). Nothing reaches the browser.
func (api *apiServer) cookieInjectorFor() func(sess session.Session, provider, namespace string) []*http.Cookie {
	return func(sess session.Session, provider, namespace string) []*http.Cookie {
		if provider != "headlamp" {
			return nil
		}
		tok, err := api.toolToken(context.Background(), sess, namespace, headlamp.Name)
		if err != nil || tok == "" {
			warnKey := keyOf(sess.Username, namespace)
			api.tokMu.Lock()
			_, warned := api.tokWarned[warnKey]
			api.tokWarned[warnKey] = true
			api.tokMu.Unlock()
			if !warned && err != nil {
				api.log.Warn("tool token not minted — headlamp will ask for a token manually (needs create serviceaccounts/token)",
					"user", sess.Username, "namespace", namespace, "err", err)
			}
			return nil
		}
		return []*http.Cookie{{Name: "headlamp-auth-main.0", Value: tok}}
	}
}

func keyOf(user, ns string) string { return user + "/" + ns }

// --- helpers -------------------------------------------------------------------

func requireSession(sessions *session.Store, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := sessions.Get(r); !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func buildScheme() *runtime.Scheme {
	sch := runtime.NewScheme()
	// Only the API groups the engine touches.
	_ = appsv1.AddToScheme(sch)
	_ = corev1.AddToScheme(sch)
	_ = networkingv1.AddToScheme(sch)
	_ = rbacv1.AddToScheme(sch)
	return sch
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func randomState() string {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(buf)
}

// sameCluster reports whether a rest config points at the cluster the
// server runs in (in-cluster config's host vs the kubeconfig's server).
func sameCluster(rc *rest.Config) bool {
	inClusterCfg, err := rest.InClusterConfig()
	if err != nil {
		return false
	}
	return hostPort(rc.Host) == hostPort(inClusterCfg.Host)
}

func hostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Host
}

// portOf extracts the port from a listen address like ":8080" or "0.0.0.0:8080".
func portOf(addr string) string {
	if i := strings.LastIndex(addr, ":"); i >= 0 {
		return addr[i:]
	}
	return ""
}

// --- namespace metrics for the Diagnostics tab -----------------------------

// vmVector extracts "namespace → value" from a VictoriaMetrics instant
// query's vector result. Series without a namespace label are skipped.
func vmVector(resp map[string]any) map[string]float64 {
	out := map[string]float64{}
	data, ok := resp["data"].(map[string]any)
	if !ok {
		return out
	}
	results, ok := data["result"].([]any)
	if !ok {
		return out
	}
	for _, r := range results {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		metric, _ := m["metric"].(map[string]any)
		ns, _ := metric["namespace"].(string)
		if ns == "" {
			continue
		}
		vals, ok := m["value"].([]any)
		if !ok || len(vals) < 2 {
			continue
		}
		v, err := strconv.ParseFloat(fmt.Sprint(vals[1]), 64)
		if err != nil {
			continue
		}
		out[ns] = v
	}
	return out
}

// vmRange extracts "namespace → [t, v] points" from a range query result.
func vmRange(resp map[string]any) map[string][][2]any {
	out := map[string][][2]any{}
	data, ok := resp["data"].(map[string]any)
	if !ok {
		return out
	}
	results, ok := data["result"].([]any)
	if !ok {
		return out
	}
	for _, r := range results {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		metric, _ := m["metric"].(map[string]any)
		ns, _ := metric["namespace"].(string)
		if ns == "" {
			continue
		}
		points, ok := m["values"].([]any)
		if !ok {
			continue
		}
		var series [][2]any
		for _, p := range points {
			pair, ok := p.([]any)
			if !ok || len(pair) < 2 {
				continue
			}
			t, _ := pair[0].(float64)
			v, err := strconv.ParseFloat(fmt.Sprint(pair[1]), 64)
			if err != nil {
				continue
			}
			series = append(series, [2]any{int64(t), v})
		}
		if len(series) > 0 {
			out[ns] = series
		}
	}
	return out
}

// metricsSummary handles GET /api/metrics/summary: the Diagnostics tab's
// namespace cards — current CPU (millicores), memory (MiB), pod counts,
// readiness and restarts per namespace in the shipper's scope. When no
// store is running the response says so (the UI offers to deploy one).
func (api *apiServer) metricsSummary(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	sh := api.metricsShippers.Get(sess.Username)
	if sh == nil {
		writeJSON(w, map[string]any{"running": false})
		return
	}
	qc := metrics.NewQueryClient(sh)
	// Scope from the per-cluster refs — the legacy flat sh.Namespaces is
	// stale after UpdateClusters and dropped non-default clusters.
	scope := sh.ScopeNamespaces()
	nsRe := "^" + strings.Join(scope, "$|^") + "$"

	cpu, err := qc.Query(r.Context(),
		fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total{namespace=~%q}[5m])) by (namespace) * 1000`, nsRe))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	mem, _ := qc.Query(r.Context(),
		fmt.Sprintf(`sum(container_memory_working_set_bytes{namespace=~%q}) by (namespace)`, nsRe))
	pods, _ := qc.Query(r.Context(),
		fmt.Sprintf(`max(periscope_namespace_pods{namespace=~%q}) by (namespace)`, nsRe))
	ready, _ := qc.Query(r.Context(),
		fmt.Sprintf(`max(periscope_namespace_pods_ready{namespace=~%q}) by (namespace)`, nsRe))
	restarts, _ := qc.Query(r.Context(),
		fmt.Sprintf(`max(periscope_namespace_pods_restarts{namespace=~%q}) by (namespace)`, nsRe))

	cpuM, memM, podsM := vmVector(cpu), vmVector(mem), vmVector(pods)
	readyM, restartsM := vmVector(ready), vmVector(restarts)

	type nsRow struct {
		Namespace     string  `json:"namespace"`
		CPUMillicores float64 `json:"cpuMillicores"`
		MemoryMiB     float64 `json:"memoryMiB"`
		Pods          float64 `json:"pods"`
		ReadyPods     float64 `json:"readyPods"`
		Restarts      float64 `json:"restarts"`
	}
	seen := map[string]bool{}
	var rows []nsRow
	for _, ns := range scope {
		if seen[ns] {
			continue
		}
		seen[ns] = true
		rows = append(rows, nsRow{
			Namespace:     ns,
			CPUMillicores: cpuM[ns],
			MemoryMiB:     memM[ns] / (1 << 20),
			Pods:          podsM[ns],
			ReadyPods:     readyM[ns],
			Restarts:      restartsM[ns],
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Namespace < rows[j].Namespace })
	writeJSON(w, map[string]any{"running": true, "namespaces": rows})
}

// metricsHistory handles GET /api/metrics/history: range data for the
// Diagnostics tab's sparklines. Query params:
//
//	metric    cpu | memory | pods | restarts
//	namespace restrict to one namespace (default: whole scope)
//	window    lookback like "3h" (default "3h"; capped by retention)
func (api *apiServer) metricsHistory(w http.ResponseWriter, r *http.Request) {
	sess, _ := api.sessions.Get(r)
	sh := api.metricsShippers.Get(sess.Username)
	if sh == nil {
		writeJSON(w, map[string]any{"running": false})
		return
	}
	metric := r.URL.Query().Get("metric")
	if metric == "" {
		metric = "cpu"
	}
	ns := r.URL.Query().Get("namespace")
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "3h"
	}
	lookback, err := time.ParseDuration(window)
	if err != nil || lookback <= 0 || lookback > 7*24*time.Hour {
		http.Error(w, "invalid window", http.StatusBadRequest)
		return
	}
	// The scope lives in the per-cluster refs (sh.Clusters) — the legacy
	// flat sh.Namespaces is stale after UpdateClusters, and using it here
	// 403'd every query for a namespace declared on a non-default cluster.
	scope := sh.ScopeNamespaces()
	if ns != "" && !slices.Contains(scope, ns) {
		http.Error(w, "namespace not in scope", http.StatusForbidden)
		return
	}

	nsSel := fmt.Sprintf(`namespace=~%q`, "^"+strings.Join(scope, "$|^")+"$")
	if ns != "" {
		nsSel = fmt.Sprintf(`namespace=%q`, ns)
	}
	var promQL string
	switch metric {
	case "cpu":
		promQL = fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total{%s}[5m])) by (namespace)`, nsSel)
	case "memory":
		// Return MiB to match summary endpoint (bytes / 1024^2)
		promQL = fmt.Sprintf(`sum(container_memory_working_set_bytes{%s}) by (namespace) / 1048576`, nsSel)
	case "pods":
		promQL = fmt.Sprintf(`max(periscope_namespace_pods{%s}) by (namespace)`, nsSel)
	case "restarts":
		promQL = fmt.Sprintf(`max(periscope_namespace_pods_restarts{%s}) by (namespace)`, nsSel)
	default:
		http.Error(w, "unknown metric", http.StatusBadRequest)
		return
	}

	qc := metrics.NewQueryClient(sh)
	end := time.Now()
	start := end.Add(-lookback)
	// ~120 points max per sparkline
	step := lookback / 120
	if step < 15*time.Second {
		step = 15 * time.Second
	}
	resp, err := qc.QueryRange(r.Context(), promQL, start, end, step)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]any{"running": true, "metric": metric, "series": vmRange(resp)})
}

// spaFileServer wraps http.FileServer with proper cache headers:
//   - index.html: Cache-Control: no-cache + ETag → the browser always
//     revalidates and picks up new deployments (without this the cached
//     index.html keeps referencing the OLD hashed bundle forever —
//     "deployed but invisible" until a manual hard-refresh)
//   - /assets/* (content-hashed by Vite): immutable, 1 year
//   - everything else: no-cache
func spaFileServer(root http.FileSystem) http.Handler {
	files := http.FileServer(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Vite content hashes: safe to cache forever
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else if strings.HasPrefix(r.URL.Path, "/public/build/") || strings.HasPrefix(r.URL.Path, "/public/img/") {
			// Embedded tools (Grafana): content-hashed filenames under
			// public/build (and stable images under public/img) — the
			// periscope proxy otherwise serves them with no cache policy at
			// all, and a cached index.html referencing OLD hashes 404s every
			// asset → the tool boots into an eternal spinner (the
			// "Diagnostics tab hangs on Loading…" report: the browser was
			// requesting runtime.5ed6f1c5.js etc., which no longer exist).
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
			// ETag on index.html: cheap revalidation, and 304s keep reloads
			// fast when nothing changed.
			if r.URL.Path == "/" || r.URL.Path == "/index.html" {
				if data, err := os.ReadFile(filepath.Join(rootDir(root), "index.html")); err == nil {
					etag := fmt.Sprintf("%q", sha256.Sum256(data))
					w.Header().Set("ETag", etag)
					if match := r.Header.Get("If-None-Match"); match == etag {
						w.WriteHeader(http.StatusNotModified)
						return
					}
				}
			}
		}
		files.ServeHTTP(w, r)
	})
}

// rootDir resolves the FileServer's root to a filesystem path (the
// staticDir is served via http.Dir; the ETag read needs the real path).
func rootDir(root http.FileSystem) string {
	if d, ok := root.(http.Dir); ok {
		return string(d)
	}
	return "."
}
