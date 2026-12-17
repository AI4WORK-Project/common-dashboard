// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package userclusters stores per-user kubeconfigs and builds per-user
// Kubernetes clients. This is the "bring your own access" feature:
//
//   - Upload: authenticated users may submit a kubeconfig; the server
//     validates it (parse + connectivity check) and persists it server-side
//     only (0600 file). It never transits back to the browser.
//   - Effect: discovery, spawning and the proxy act AS THE USER's identity.
//     Cluster RBAC becomes the visibility gate for that user — a conscious
//     amendment of spec D31/D32 (machine-account decoupling) for this mode;
//     the default cluster remains grant-gated (D28).
//
// Shortcut ledger: kubeconfigs are plaintext files on the server
// filesystem for the MVP; the real deployment moves them to encrypted
// storage / a secret manager.
package userclusters

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	authzv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	ctrl "sigs.k8s.io/controller-runtime/pkg/client"
)

// DialerBuilder builds the proxy dialer for a rest config (wired by main
// to avoid an import cycle with the proxy package).
type DialerBuilder func(cfg *rest.Config) (interface{}, error)

// Cluster is one user's uploaded Kubernetes access.
// A user can have multiple clusters (kubeconfigs), each identified by a name.
type Cluster struct {
	Name        string // user-defined name/alias for this cluster
	Username    string
	ContextName string
	ServerURL   string
	RestConfig  *rest.Config
	Client      ctrl.Client
	// Access describes what the identity can actually do — evaluated at
	// upload/reload via SelfSubjectAccessReviews, so the UI can explain
	// an empty portfolio ("connected, but this identity cannot list
	// workloads") instead of surfacing it as a mystery.
	Access AccessReport
}

// AccessReport is the per-identity RBAC check the platform needs.
type AccessReport struct {
	CanListNamespaces bool   `json:"canListNamespaces"`
	CanListWorkloads  bool   `json:"canListWorkloads"` // pods OR deployments anywhere probed
	Detail            string `json:"detail,omitempty"` // human explanation when restricted
	// Degraded: at least one SSAR probe ERRORED (network/timeout) — the
	// verdicts may be false negatives. Internal only; a degraded negative
	// verdict is retried at registration and self-heals on later polls.
	Degraded bool `json:"-"`
}

// Registry holds all uploaded clusters.
// Keyed by username -> clusterName -> Cluster
type Registry struct {
	mu           sync.RWMutex
	dir          string
	scheme       *runtime.Scheme
	byUser       map[string]map[string]*Cluster // username -> clusterName -> Cluster
	dialers      map[string]interface{}         // username/clusterName -> proxy.Dialer
	log          *slog.Logger
	builder      DialerBuilder
	candidates   []string                      // namespace candidates for restricted-identity checks
	inCluster    bool                          // server runs inside its own deploy cluster (dialer choice)
	userNS       map[string]map[string][]string // username -> clusterName -> []namespace
	metricsStore map[string]string             // user/clusterName -> "<ns>/<storeName>" for the headlamp plugin
}

func (r *Registry) SetInCluster(v bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inCluster = v
}

func (r *Registry) SetCandidates(names []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.candidates = names
}

// NewRegistry creates the store directory and reloads previously uploaded
// kubeconfigs (so uploads survive server restarts). candidates MUST be
// passed here (not via SetCandidates afterwards): the reload evaluates
// each stored identity's access, and a reload that runs without
// candidates probes ONLY cluster-scope — a restricted identity would be
// cached as "can't inspect anything" until re-upload (the startup
// false-negative bug).
func NewRegistry(dir string, scheme *runtime.Scheme, candidates []string, log *slog.Logger) (*Registry, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	r := &Registry{dir: dir, scheme: scheme, byUser: map[string]map[string]*Cluster{}, dialers: map[string]interface{}{}, log: log, userNS: map[string]map[string][]string{}, metricsStore: map[string]string{}, candidates: candidates}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			log.Warn("usercluster reload failed", "file", name, "err", err)
			continue
		}
		// File format: username[.clusterName].yaml
		base := strings.TrimSuffix(name, ".yaml")
		user, clusterName, _ := strings.Cut(base, ".")
		if clusterName == "" {
			clusterName = "default"
		}
		if nsData, err := os.ReadFile(filepath.Join(dir, user+"."+clusterName+".namespaces")); err == nil {
			var list []string
			if json.Unmarshal(nsData, &list) == nil && len(list) > 0 {
				if r.userNS[user] == nil {
					r.userNS[user] = map[string][]string{}
				}
				r.userNS[user][clusterName] = list
			}
		}
		cl, err := r.build(context.Background(), user, data)
		if err != nil {
			log.Warn("usercluster reload invalid", "file", name, "err", err)
			continue
		}
		cl.Name = clusterName
		if r.byUser[user] == nil {
			r.byUser[user] = map[string]*Cluster{}
		}
		r.byUser[user][clusterName] = cl
		if r.builder != nil {
			if d, err := r.builder(cl.RestConfig); err == nil {
				r.dialers[user+"/"+clusterName] = d
			}
		}
		log.Info("usercluster reloaded", "user", user, "cluster", clusterName, "context", cl.ContextName, "server", cl.ServerURL)
	}
	return r, nil
}

func (r *Registry) Scheme() *runtime.Scheme { return r.scheme }

// EnsureInClusterFallback registers an in-cluster (ServiceAccount)
// identity as the DEFAULT cluster for every user who has not uploaded a
// kubeconfig. Enabled with --default-in-cluster (demo deployments running
// as their own SA); the BYO-kubeconfig model stays untouched — an upload
// always overrides the fallback, disconnect restores it.
func (r *Registry) EnsureInClusterFallback(scheme *runtime.Scheme) error {
	if !r.inCluster {
		return fmt.Errorf("in-cluster fallback requested but server is not in a cluster")
	}
	restCfg, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("in-cluster config: %w", err)
	}
	restCfg.Timeout = 15 * time.Second
	kcs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return fmt.Errorf("client: %w", err)
	}
	// High rate limit: discovery fans out hundreds of list calls (160+ namespaces
	// x 4 resource types); the client-go default (5 QPS) queues them past the
	// context deadline ("rate limiter Wait ... would exceed context deadline").
	restCfg.QPS = 200
	restCfg.Burst = 400
	ctrlClient, err := ctrl.New(restCfg, ctrl.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("controller client: %w", err)
	}
	access := r.evaluateAccess(context.Background(), kcs)
	if !access.CanListWorkloads && access.Degraded {
		access = r.evaluateAccess(context.Background(), kcs)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byUser["*sa"]; !exists {
		r.byUser["*sa"] = map[string]*Cluster{
			"default": {
				Name:        "default",
				Username:    "*sa",
				ContextName: "in-cluster (serviceaccount)",
				ServerURL:   restCfg.Host,
				RestConfig:  restCfg,
				Client:      ctrlClient,
				Access:      access,
			},
		}
		if r.builder != nil {
			if d, err := r.builder(restCfg); err == nil {
				r.dialers["*sa/default"] = d
			} else {
				r.log.Warn("in-cluster SA dialer build failed", "err", err)
			}
		}
		r.log.Info("in-cluster SA fallback registered", "access", access)
	}
	return nil
}

// Get returns a specific cluster for the user by name.
// If clusterName is empty, returns the first (default) cluster.
// Falls back to in-cluster SA (*sa) if no user clusters exist.
// Get returns a specific cluster for the user by name.
// If clusterName is empty, returns the first (default) cluster.
// Falls back to in-cluster SA (*sa) if no user clusters exist.
func (r *Registry) Get(user, clusterName string) (*Cluster, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.byUser[user]
	if len(clusters) == 0 {
		if sa, ok := r.byUser["*sa"]; ok {
			for _, cl := range sa {
				return cl, true
			}
		}
		return nil, false
	}
	if clusterName == "" {
		// Return the FIRST cluster in SORTED name order — map iteration is
		// random in Go, so a bare `range` here returned a different cluster
		// on every call (toolsStatus found the headlamp via "default" while
		// deployHeadlamp got "mosaic" and reported it missing). All callers
		// of Get(user, "") expect the same deterministic default; kubeconfig
		// status uses the same sorted-first rule for isDefault.
		names := make([]string, 0, len(clusters))
		for name := range clusters {
			names = append(names, name)
		}
		sort.Strings(names)
		return clusters[names[0]], true
	}
	cl, ok := clusters[clusterName]
	return cl, ok
}

// GetAll returns all clusters for the user (used by the kubeconfigStatus
// handler to build the clusters[] list for the frontend).
func (r *Registry) GetAll(user string) map[string]*Cluster {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.byUser[user]
	out := make(map[string]*Cluster, len(clusters))
	for name, cl := range clusters {
		out[name] = cl
	}
	return out
}

// GetAllClients returns the controller clients for ALL of the user's
// clusters — used by the discovery handler to probe across every cluster
// simultaneously (the multi-kubeconfig model: no single "active" cluster).
func (r *Registry) GetAllClients(user string) []ctrl.Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.byUser[user]
	out := make([]ctrl.Client, 0, len(clusters))
	for _, cl := range clusters {
		out = append(out, cl.Client)
	}
	return out
}

// GetAllNamespaces returns the union of declared namespaces across ALL
// of the user's clusters — used by the discovery handler to probe
// every declared namespace on every cluster.
func (r *Registry) GetAllNamespaces(user string) map[string][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.userNS[user]
	out := make(map[string][]string, len(clusters))
	for name, list := range clusters {
		out[name] = append([]string(nil), list...)
	}
	return out
}

// HasUploaded reports whether the user uploaded any kubeconfig
// (vs running on the in-cluster SA fallback).
func (r *Registry) HasUploaded(user string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.byUser[user]
	return len(clusters) > 0
}

// Dialer returns the stored proxy dialer for a user's specific cluster.
func (r *Registry) Dialer(user, clusterName string) (interface{}, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if clusterName == "" {
		// Try to find any dialer for this user
		for k, v := range r.dialers {
			if strings.HasPrefix(k, user+"/") {
				return v, true
			}
		}
		return nil, false
	}
	d, ok := r.dialers[user+"/"+clusterName]
	return d, ok
}

func (r *Registry) SetDialerBuilder(b DialerBuilder) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.builder = b
}

// EnsureDialers builds proxy dialers for every registered cluster that
// lacks one. The startup reload runs BEFORE SetDialerBuilder (the builder
// needs the in-cluster rest config wired in main after the registry), so
// clusters reloaded from disk come up WITHOUT a dialer — every proxied
// request then 412s "no cluster connected" until a manual re-upload.
func (r *Registry) EnsureDialers() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.builder == nil {
		return
	}
	for user, clusters := range r.byUser {
		for name, cl := range clusters {
			key := user + "/" + name
			if _, ok := r.dialers[key]; ok {
				continue
			}
			d, err := r.builder(cl.RestConfig)
			if err != nil {
				r.log.Warn("dialer build failed (startup)", "user", user, "cluster", name, "err", err)
				continue
			}
			r.dialers[key] = d
			r.log.Info("dialer built (startup)", "user", user, "cluster", name)
		}
	}
}

// Remove removes a specific cluster (or all clusters if clusterName is empty)
// for the user. Returns an error if the cluster doesn't exist.
func (r *Registry) Remove(user, clusterName string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	clusters := r.byUser[user]
	if len(clusters) == 0 {
		return fmt.Errorf("no clusters for user %s", user)
	}
	if clusterName == "" {
		// Remove all clusters for this user
		for name := range r.byUser[user] {
			os.Remove(filepath.Join(r.dir, sanitize(user)+"."+name+".yaml"))
			os.Remove(filepath.Join(r.dir, sanitize(user)+"."+name+".namespaces"))
		}
		delete(r.byUser, user)
		delete(r.userNS, user)
		// Clean up dialers
		for k := range r.dialers {
			if strings.HasPrefix(k, user+"/") {
				delete(r.dialers, k)
			}
		}
		// Clean up metrics store
		for k := range r.metricsStore {
			if strings.HasPrefix(k, user+"/") {
				delete(r.metricsStore, k)
			}
		}
		return nil
	}
	clusters = r.byUser[user]
	if _, ok := clusters[clusterName]; !ok {
		return fmt.Errorf("cluster %s not found for user %s", clusterName, user)
	}
	// Remove specific cluster
	os.Remove(filepath.Join(r.dir, sanitize(user)+"."+clusterName+".yaml"))
	os.Remove(filepath.Join(r.dir, sanitize(user)+"."+clusterName+".namespaces"))
	delete(r.byUser[user], clusterName)
	if len(r.byUser[user]) == 0 {
		delete(r.byUser, user)
	}
	// Clean up dialer
	delete(r.dialers, user+"/"+clusterName)
	// Clean up userNS
	if r.userNS[user] != nil {
		delete(r.userNS[user], clusterName)
		if len(r.userNS[user]) == 0 {
			delete(r.userNS, user)
		}
	}
	// Clean up metrics store
	delete(r.metricsStore, user+"/"+clusterName)
	return nil
}

// SetUserNamespaces sets the declared namespaces for a user's specific cluster.
// Returns accepted and rejected namespaces with reasons.
func (r *Registry) SetUserNamespaces(ctx context.Context, user string, requested []string, uc *Cluster) (accepted []string, rejected map[string]string) {
	rejected = map[string]string{}
	if len(requested) == 0 {
		return nil, rejected
	}
	// Determine which cluster these namespaces belong to
	// For now, we assume they belong to the cluster in uc
	clusterName := "default"
	if uc != nil && uc.Name != "" {
		clusterName = uc.Name
	}
	
	accepted = []string{}
	r.mu.Lock()
	if r.userNS == nil {
		r.userNS = map[string]map[string][]string{}
	}
	if r.userNS[user] == nil {
		r.userNS[user] = map[string][]string{}
	}
	existing := r.userNS[user][clusterName]
	existingSet := make(map[string]bool)
	for _, n := range existing {
		existingSet[n] = true
	}
	r.mu.Unlock()

	for _, n := range requested {
		if existingSet[n] {
			accepted = append(accepted, n)
			continue
		}
		// Validate namespace name
		if !regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`).MatchString(n) {
			rejected[n] = "invalid namespace name"
			continue
		}
		// Check if user can access this namespace (SSAR)
		// Use the cluster client from uc
		if uc == nil {
			rejected[n] = "no cluster client available"
			continue
		}
		sar := &authzv1.SelfSubjectAccessReview{
			Spec: authzv1.SelfSubjectAccessReviewSpec{
				ResourceAttributes: &authzv1.ResourceAttributes{
					Namespace: n,
					Verb:      "list",
					Resource:  "pods",
				},
			},
		}
		kcs, err := kubernetes.NewForConfig(uc.RestConfig)
		if err != nil {
			rejected[n] = "cluster client error"
			continue
		}
		// Per-namespace SSAR timeout: an unreachable cluster must not
		// block the declaration — 10s bounds the probe independently
		ssarCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := kcs.AuthorizationV1().SelfSubjectAccessReviews().Create(ssarCtx, sar, metav1.CreateOptions{})
		cancel()
		if err != nil {
			rejected[n] = "validation error"
			continue
		}
		if !out.Status.Allowed {
			rejected[n] = "no list permission for pods/deployments in this namespace"
			continue
		}
		accepted = append(accepted, n)
	}

	// Update stored namespaces — under THIS cluster's bucket. The old code
	// hardcoded "default" here: a namespace accepted against the mosaic
	// cluster was stored in the default bucket (a cluster where it does
	// not exist), kubeconfig status then advertised it as the org
	// cluster's namespaceScope, the map's Headlamp instance (running with
	// the org kubeconfig) never saw it, and the target cluster's
	// .namespaces file was deleted by the mismatched persist call.
	r.mu.Lock()
	if r.userNS == nil {
		r.userNS = map[string]map[string][]string{}
	}
	if r.userNS[user] == nil {
		r.userNS[user] = map[string][]string{}
	}
	existingSet = make(map[string]bool)
	for _, n := range r.userNS[user][clusterName] {
		existingSet[n] = true
	}
	for _, n := range accepted {
		if !existingSet[n] {
			r.userNS[user][clusterName] = append(r.userNS[user][clusterName], n)
			existingSet[n] = true
		}
	}
	r.mu.Unlock()
	// persistUserNamespaces acquires r.mu.RLock() — calling it while
	// holding r.mu.Lock() (write lock) self-deadlocks in Go's non-reentrant
	// sync.RWMutex. Must be called AFTER the write lock is released.
	r.persistUserNamespaces(user, clusterName)

	// Trigger metrics store expansion for new namespaces
	_ = r.UserNamespaces("", "")
	if r.metricsStore != nil {
		// TODO: update metrics shipper namespaces
	}
	return accepted, rejected
}

// RemoveUserNamespace drops one namespace from the given cluster's
// declared list. With clusterName=="" it removes the namespace from
// EVERY cluster bucket (the caller doesn't know where it lives).
func (r *Registry) RemoveUserNamespace(user, namespace, clusterName string) {
	r.mu.Lock()
	buckets := []string{}
	if clusterName == "" {
		for name := range r.userNS[user] {
			buckets = append(buckets, name)
		}
	} else {
		buckets = []string{clusterName}
	}
	for _, bucket := range buckets {
		list := r.userNS[user][bucket]
		out := list[:0]
		for _, n := range list {
			if n != namespace {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			r.userNS[user][bucket] = out
		} else {
			delete(r.userNS[user], bucket)
		}
	}
	if len(r.userNS[user]) == 0 {
		delete(r.userNS, user)
	}
	r.mu.Unlock()
	for _, bucket := range buckets {
		r.persistUserNamespaces(user, bucket)
	}
}

// ResetUserNamespaces clears the user's declared namespaces (a new
// kubeconfig invalidates declarations made against the previous one)
// and the metrics store address (it lived in one of them).
func (r *Registry) ResetUserNamespaces(user string) {
	r.mu.Lock()
	delete(r.userNS, user)
	delete(r.metricsStore, user)
	r.mu.Unlock()
	r.persistUserNamespaces(user, "default")
}

// SetMetricsAddr records the user's metrics store address ("<ns>/<name>").
// clusterName identifies which cluster the store belongs to.
func (r *Registry) SetMetricsAddr(user, clusterName, addr string) {
	r.mu.Lock()
	if r.metricsStore == nil {
		r.metricsStore = map[string]string{}
	}
	r.metricsStore[user+"/"+clusterName] = addr
	r.mu.Unlock()
}

// MetricsAddr returns the recorded store address, if any.
func (r *Registry) MetricsAddr(user, clusterName string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.metricsStore[user+"/"+clusterName]
	return a, ok
}

// UserNamespaces returns the user's manually-declared namespaces for a specific cluster.
// If clusterName is empty, returns all namespaces across all clusters (sorted).
//
// UserNamespacesByCluster returns the same set grouped by cluster name —
// the Apps tab's Namespaces list uses the grouping to render discrete
// dividers between namespaces belonging to different clusters.
func (r *Registry) UserNamespacesByCluster(user string) map[string][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.userNS[user]
	out := make(map[string][]string, len(clusters))
	for name, list := range clusters {
		sorted := append([]string(nil), list...)
		sort.Strings(sorted)
		out[name] = sorted
	}
	return out
}

func (r *Registry) UserNamespaces(user, clusterName string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	clusters := r.userNS[user]
	if len(clusters) == 0 {
		return nil
	}
	if clusterName == "" {
		// Return all namespaces across all clusters
		var all []string
		for _, list := range clusters {
			all = append(all, list...)
		}
		sort.Strings(all)
		return all
	}
	list := r.userNS[user][clusterName]
	return append([]string(nil), list...)
}

func (r *Registry) persistUserNamespaces(user, clusterName string) {
	if clusterName == "" {
		entries, _ := os.ReadDir(r.dir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), sanitize(user)+".") && strings.HasSuffix(e.Name(), ".namespaces") {
				os.Remove(filepath.Join(r.dir, e.Name()))
			}
		}
		return
	}
	r.mu.RLock()
	userClusters := r.userNS[user]
	r.mu.RUnlock()
	path := filepath.Join(r.dir, sanitize(user)+"."+clusterName+".namespaces")
	list, ok := userClusters[clusterName]
	if !ok {
		os.Remove(path)
		return
	}
	data, _ := json.Marshal(list)
	os.WriteFile(path, data, 0o600)
}

// MergedKubeconfig builds ONE multi-context kubeconfig containing every
// cluster the user has uploaded. Per-user tools (headlamp) mount it so
// their cluster switcher offers all of the user's clusters — with the
// single-cluster kubeconfig the map was locked to the first cluster's
// context and namespaces declared on other clusters were invisible.
// Context/cluster/user names are preserved (the map's iframe URL derives
// from the original context name); on collision the incoming entry is
// qualified with the storage cluster name. current-context points at the
// sorted-first cluster (the same deterministic default as Get(user, "")).
func (r *Registry) MergedKubeconfig(user string) ([]byte, bool) {
	r.mu.RLock()
	registered := r.byUser[user]
	names := make([]string, 0, len(registered))
	for name := range registered {
		names = append(names, name)
	}
	r.mu.RUnlock()
	if len(names) == 0 {
		return nil, false
	}
	sort.Strings(names)
	out := clientcmdapi.NewConfig()
	merged := false
	for _, name := range names {
		data, ok := r.KubeconfigFor(user, name)
		if !ok {
			continue
		}
		cfg, err := clientcmd.Load(data)
		if err != nil {
			r.log.Warn("merged kubeconfig: skip unparseable file", "user", user, "cluster", name, "err", err)
			continue
		}
		if len(cfg.Contexts) == 0 {
			continue
		}
		qualify := func(orig string) string {
			if _, exists := out.Contexts[orig]; !exists {
				return orig
			}
			return name + "-" + orig
		}
		qualifyCluster := func(orig string) string {
			if _, exists := out.Clusters[orig]; !exists {
				return orig
			}
			return name + "-" + orig
		}
		qualifyUser := func(orig string) string {
			if _, exists := out.AuthInfos[orig]; !exists {
				return orig
			}
			return name + "-" + orig
		}
		for cn, cl := range cfg.Clusters {
			c := *cl
			cq := qualifyCluster(cn)
			if cq != cn {
				// context refs below use the ORIGINAL cluster name; fix them up
				for _, ctx := range cfg.Contexts {
					if ctx.Cluster == cn {
						ctx.Cluster = cq
					}
				}
			}
			out.Clusters[cq] = &c
		}
		for un, ui := range cfg.AuthInfos {
			u := *ui
			out.AuthInfos[qualifyUser(un)] = &u
		}
		for xn, x := range cfg.Contexts {
			c := *x
			out.Contexts[qualify(xn)] = &c
		}
		if out.CurrentContext == "" {
			out.CurrentContext = cfg.CurrentContext
		}
		merged = true
	}
	if !merged {
		return nil, false
	}
	// current-context must be the sorted-first cluster's context (the
	// deterministic default), not whatever the last file carried
	first, ok := r.KubeconfigFor(user, names[0])
	if ok {
		if cfg, err := clientcmd.Load(first); err == nil && cfg.CurrentContext != "" {
			out.CurrentContext = cfg.CurrentContext
		}
	}
	data, err := clientcmd.Write(*out)
	if err != nil {
		r.log.Warn("merged kubeconfig write failed", "user", user, "err", err)
		return nil, false
	}
	return data, true
}

// KubeconfigFor returns the stored kubeconfig bytes for a user (used to
// mount per-user tool credentials — never sent to browsers).
// KubeconfigFor returns the stored kubeconfig bytes for a user's specific
// cluster (used to mount per-user tool credentials — never sent to browsers).
func (r *Registry) KubeconfigFor(user, clusterName string) ([]byte, bool) {
	if clusterName == "" {
		clusterName = "default"
	}
	data, err := os.ReadFile(filepath.Join(r.dir, sanitize(user)+"."+clusterName+".yaml"))
	if err != nil {
		return nil, false
	}
	return data, true
}

// Upload validates and persists a kubeconfig for the user's named cluster.
// Each cluster is stored in its own file (user.clusterName.yaml) so multiple
// kubeconfigs coexist — uploading a NEW cluster name does NOT overwrite
// existing ones. Returns the registered cluster.
func (r *Registry) Upload(ctx context.Context, user, clusterName string, data []byte) (*Cluster, error) {
	if clusterName == "" {
		clusterName = "default"
	}
	cl, err := r.build(context.Background(), user, data)
	if err != nil {
		return nil, err
	}
	cl.Name = clusterName
	if err := os.WriteFile(filepath.Join(r.dir, sanitize(user)+"."+clusterName+".yaml"), data, 0o600); err != nil {
		return nil, fmt.Errorf("persist kubeconfig: %w", err)
	}
	r.mu.Lock()
	if r.byUser[user] == nil {
		r.byUser[user] = map[string]*Cluster{}
	}
	r.byUser[user][clusterName] = cl
	if r.builder != nil {
		if d, err := r.builder(cl.RestConfig); err == nil {
			r.dialers[user+"/"+clusterName] = d
		} else {
			r.mu.Unlock()
			return nil, fmt.Errorf("dialer: %w", err)
		}
	}
	r.mu.Unlock()
	r.log.Info("kubeconfig uploaded", "user", user, "cluster", clusterName, "context", cl.ContextName, "server", cl.ServerURL)
	return cl, nil
}

// build parses, resolves the current context, checks connectivity and
// constructs the per-user client.
func (r *Registry) build(ctx context.Context, user string, data []byte) (*Cluster, error) {
	apiCfg, err := clientcmd.Load(data) // parse only — no FS/env resolution
	if err != nil {
		return nil, fmt.Errorf("invalid kubeconfig: %w", err)
	}
	if len(apiCfg.Contexts) == 0 {
		return nil, fmt.Errorf("kubeconfig has no contexts")
	}
	ctxName := apiCfg.CurrentContext
	if ctxName == "" {
		for name := range apiCfg.Contexts {
			ctxName = name
			break
		}
	}
	if _, ok := apiCfg.Contexts[ctxName]; !ok {
		return nil, fmt.Errorf("current context %q not found", ctxName)
	}

	cc, err := clientcmd.NewClientConfigFromBytes(data)
	if err != nil {
		return nil, fmt.Errorf("kubeconfig client config: %w", err)
	}
	restCfg, err := cc.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("resolve context %q: %w", ctxName, err)
	}
	restCfg.Timeout = 15 * time.Second
	_ = ctx

	// Connectivity check: fail fast when the API server is unreachable or
	// the credentials are rejected — but NEVER on the identity's permission
	// profile. A restricted identity (the normal case) may have no access to
	// any *known* namespace, yet the user can still declare the namespaces
	// they work in (each is validated via SSAR at declaration time, see
	// SetUserNamespaces). Creating a SelfSubjectAccessReview is always
	// permitted for the requesting identity, so a successful SSAR proves the
	// API server is reachable and the credentials are accepted — exactly what
	// "fail fast" needs.
	kcs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("kubernetes client: %w", err)
	}
	ping := &authzv1.SelfSubjectAccessReview{
		Spec: authzv1.SelfSubjectAccessReviewSpec{
			ResourceAttributes: &authzv1.ResourceAttributes{
				Verb:     "get",
				Resource: "namespaces",
			},
		},
	}
	if _, err := kcs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, ping, metav1.CreateOptions{}); err != nil {
		return nil, fmt.Errorf("connectivity check: %w", err)
	}

	// High rate limit (see build): discovery's burst of list calls must not
	// queue behind the client-go default 5 QPS limiter.
	restCfg.QPS = 200
	restCfg.Burst = 400
	ctrlClient, err := ctrl.New(restCfg, ctrl.Options{Scheme: r.scheme})
	if err != nil {
		return nil, fmt.Errorf("controller client: %w", err)
	}

	access := r.evaluateAccess(ctx, kcs)

	return &Cluster{
		Name:        "default",
		Username:    user,
		ContextName: ctxName,
		ServerURL:   restCfg.Host,
		RestConfig:  restCfg,
		Client:      ctrlClient,
		Access:      access,
	}, nil
}

// evaluateAccess probes what the identity can actually do in the cluster.
func (r *Registry) evaluateAccess(ctx context.Context, kcs *kubernetes.Clientset) AccessReport {
	rep := AccessReport{}
	degraded := false
	list := func(namespace, resource string) bool {
		sar := &authzv1.SelfSubjectAccessReview{
			Spec: authzv1.SelfSubjectAccessReviewSpec{
				ResourceAttributes: &authzv1.ResourceAttributes{
					Namespace: namespace,
					Verb:      "list",
					Resource:  resource,
				},
			},
		}
		out, err := kcs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, sar, metav1.CreateOptions{})
		if err != nil {
			degraded = true
			return false
		}
		return out.Status.Allowed
	}

	rep.CanListNamespaces = list("", "namespaces")
	// Workload access: cluster-scope OR any of the candidate namespaces.
	rep.CanListWorkloads = list("", "pods") || list("", "deployments")
	if !rep.CanListWorkloads && r.candidates != nil {
		for _, ns := range r.candidates {
			if list(ns, "pods") || list(ns, "deployments") {
				rep.CanListWorkloads = true
				break
			}
		}
	}
	rep.Degraded = degraded
	if !rep.CanListWorkloads {
		if degraded {
			rep.Detail = "the access probe hit errors (network or timeout) — some permission checks were inconclusive; reconnecting the cluster retries the probe"
		} else {
			rep.Detail = "this identity has no workload permissions (list pods/deployments) at cluster scope or in any configured candidate namespace — ask your cluster admin for the Periscope RBAC checklist"
		}
	}
	return rep
}

// ReevaluateAccess re-runs the access probe for a user's stored cluster
// (or the shared fallback) and updates the cached report — degraded
// negative verdicts self-heal here instead of sticking until re-upload.
// Returns the fresh report (ok=false when nothing is registered).
func (r *Registry) ReevaluateAccess(user string) (AccessReport, bool) {
	r.mu.RLock()
	clusters := r.byUser[user]
	r.mu.RUnlock()
	if len(clusters) == 0 {
		if cl, ok := r.byUser["*sa"]; ok {
			for _, cl := range cl {
				kcs, err := kubernetes.NewForConfig(cl.RestConfig)
				if err != nil {
					return AccessReport{}, false
				}
				rep := r.evaluateAccess(context.Background(), kcs)
				r.mu.Lock()
				cl.Access = rep
				r.mu.Unlock()
				return rep, true
			}
		}
		return AccessReport{}, false
	}
	for _, cl := range clusters {
		kcs, err := kubernetes.NewForConfig(cl.RestConfig)
		if err != nil {
			continue
		}
		rep := r.evaluateAccess(context.Background(), kcs)
		r.mu.Lock()
		cl.Access = rep
		r.mu.Unlock()
		return rep, true
	}
	return AccessReport{}, false
}

func sanitize(s string) string {
	re := regexp.MustCompile(`[^a-zA-Z0-9._-]`)
	return re.ReplaceAllString(s, "_")
}
