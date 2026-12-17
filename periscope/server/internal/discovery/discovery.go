// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package discovery loads the Periscope discovery config file (shortcut
// ledger #1: the file is the authoritative discovery source for the MVP)
// and probes Kubernetes namespaces for known tool workloads.
package discovery

import (
	"sync"
	"context"
	"fmt"
	"sort"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ai4work/periscope/server/internal/providers"
)

type PodHealth struct {
	Running int   `json:"running"`
	Total   int   `json:"total"`
	Pods    []Pod `json:"pods,omitempty"`
}

type Pod struct {
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
	Phase string `json:"phase"`
}

// Result is the API-facing view of one namespace's discovery state.
type Result struct {
	Name            string                     `json:"name"`
	Environment     string                     `json:"environment"`
	AdminUIAllowed  bool                       `json:"adminUiAllowed"`
	Detections      []providers.Detection      `json:"detections"`
	CompanionUptake map[string]map[string]bool `json:"companionUptake"` // detection key -> companion id -> running
	PodHealth       *PodHealth                 `json:"podHealth,omitempty"`
	// ProbeError is set when the namespace could not be probed (e.g. it
	// does not exist or is unreachable). Degradation is visible, not a
	// wholesale API failure (spec: degrade gracefully and visibly).
	ProbeError string `json:"probeError,omitempty"`
}

// Service probes namespaces and computes detections using the config file
// (authoritative), then provider label/image detection (additional). The
// Kubernetes client is per-call: the default cluster client, or the
// calling user's uploaded-cluster client (bring-your-own-access mode).
type Service struct {
	cfg      *Config
	registry *providers.Registry
}

func New(cfg *Config, registry *providers.Registry) *Service {
	return &Service{cfg: cfg, registry: registry}
}

func (s *Service) Config() *Config {
	return s.cfg
}

func (s *Service) Providers() *providers.Registry {
	return s.registry
}

// All probes every configured namespace (the config file is the namespace
// universe for the MVP — shortcut ledger #1). A namespace that cannot be
// probed yields a result with ProbeError set; one bad namespace never
// fails the whole portfolio view.
func (s *Service) All(ctx context.Context, cl client.Client) ([]Result, error) {
	results := make([]Result, 0, len(s.cfg.Namespaces))
	for _, entry := range s.cfg.Namespaces {
		r, err := s.One(ctx, cl, entry.Name)
		if err != nil {
			results = append(results, Result{
				Name:           entry.Name,
				Environment:    entry.Environment,
				AdminUIAllowed: entry.AdminUIAllowed(),
				ProbeError:     err.Error(),
			})
			continue
		}
		results = append(results, r)
	}
	return results, nil
}

// One probes a single namespace and computes its detections.
// Accessible discovers every namespace the calling identity can list —
// the bring-your-own-access mode, where cluster RBAC is the visibility
// gate. System namespaces are skipped; environment classification comes
// from namespace labels (periscope.example.com/environment) or the
// config file, defaulting to development.
//
// RBAC-restricted identities (the normal case — few kubeconfigs are
// cluster-admin): cluster-scope namespace enumeration may itself be
// forbidden. Kubernetes cannot enumerate "namespaces you can access",
// so the fallback probes CANDIDATE namespaces from the platform config
// (config/example.yaml `namespaces` list — their primary role is now
// this candidate list) and drops those the identity's RBAC forbids.
func (s *Service) Accessible(ctx context.Context, cl client.Client, extraNamespaces []string) ([]Result, error) {
	candidates, labelled, err := s.candidates(ctx, cl, extraNamespaces)
	if err != nil {
		return nil, err
	}
	// PARALLEL per-namespace snapshots: each One() is 4+ API lists, and
	// an enumerating identity can see 160+ namespaces (test cluster) —
	// sequentially that is a ~10s scan on every /api/namespaces call,
	// which was the Apps tab's entire "Loading…" phase. A bounded worker
	// pool keeps the API load sane while collapsing the scan to
	// (namespaces / workers) * per-ns cost. Results keep candidate order.
	const maxWorkers = 8
	byName := make(map[string]Result, len(candidates))
	var mu sync.Mutex
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup
	for _, name := range candidates {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r, err := s.One(ctx, cl, name)
			if err != nil {
				if apierrors.IsForbidden(err) {
					// The identity cannot see this namespace: invisible,
					// per RBAC-governed visibility (not an error state).
					return
				}
				r = Result{
					Name:        name,
					Environment: labelled[name],
					ProbeError:  err.Error(),
				}
			}
			// The namespace's environment LABEL is authoritative over the
			// config entry (it is what the cluster operators actually set).
			if env := labelled[name]; env != "" {
				entry := s.cfg.Entry(name)
				r.Environment = env
				r.AdminUIAllowed = env != EnvProduction || entry.AllowAdminUI
			}
			mu.Lock()
			byName[name] = r
			mu.Unlock()
		}(name)
	}
	wg.Wait()
	results := make([]Result, 0, len(byName))
	for _, name := range candidates { // candidate order preserved
		if r, ok := byName[name]; ok {
			results = append(results, r)
		}
	}
	return results, nil
}

// candidates returns (namespace names, per-name environment labels).
// Cluster-scope enumeration when permitted; config-file list as the
// restricted-identity fallback (union of both — cheap probes decide).
func (s *Service) candidates(ctx context.Context, cl client.Client, extraNamespaces []string) ([]string, map[string]string, error) {
	seen := map[string]bool{}
	names := []string{}
	labelled := map[string]string{}

	// Strict existence-visibility (same rule as the engine's scan set):
	// when the identity cannot enumerate namespaces, ONLY user-declared
	// namespaces are probed — the config's names never leak into a
	// restricted identity's view.
	var nss corev1.NamespaceList
	listErr := cl.List(ctx, &nss)
	if listErr == nil {
		for _, ns := range nss.Items {
			if strings.HasPrefix(ns.Name, "kube-") || ns.Name == "kubernetes-dashboard" || ns.Name == "periscope" {
				continue
			}
			env := ns.Labels["periscope.example.com/environment"]
			if env == "" {
				env = s.cfg.Entry(ns.Name).Environment
			}
			seen[ns.Name] = true
			names = append(names, ns.Name)
			labelled[ns.Name] = env
		}
		// enumerating identity: config candidates ride along
		for _, entry := range s.cfg.Namespaces {
			if !seen[entry.Name] {
				seen[entry.Name] = true
				names = append(names, entry.Name)
			}
		}
	} else if !apierrors.IsForbidden(listErr) {
		return nil, nil, fmt.Errorf("list namespaces: %w", listErr)
	}
	for _, extra := range extraNamespaces {
		if !seen[extra] {
			seen[extra] = true
			names = append(names, extra)
			if _, ok := labelled[extra]; !ok {
				labelled[extra] = s.cfg.Entry(extra).Environment
			}
		}
	}
	return names, labelled, nil
}

func (s *Service) One(ctx context.Context, cl client.Client, namespace string) (Result, error) {
	entry := s.cfg.Entry(namespace)

	snap, err := s.snapshot(ctx, cl, namespace)
	if err != nil {
		return Result{}, err
	}

	// Calculate pod health for the namespace
	podHealth := s.calculatePodHealth(snap)

	res := Result{
		Name:            namespace,
		Environment:     entry.Environment,
		AdminUIAllowed:  entry.AdminUIAllowed(),
		Detections:      []providers.Detection{},
		CompanionUptake: map[string]map[string]bool{},
		PodHealth:       podHealth,
	}
	taken := map[string]bool{}

	// 1. Config hints are authoritative (companion doc §8: explicit first).
	for _, h := range entry.Hints {
		if _, ok := s.registry.Get(h.Type); !ok {
			continue // unknown type: the UI surfaces "no provider"; not silently guessed
		}
		var svc *corev1.Service
		for i := range snap.Services {
			if snap.Services[i].Name == h.Service {
				svc = &snap.Services[i]
				break
			}
		}
		if svc == nil {
			continue // hint points at a service that does not (yet) exist
		}
		d := providers.Detection{
			Type: h.Type, Namespace: namespace,
			Service: h.Service, Port: h.Port,
			CredentialsSecret: h.CredentialsSecret,
			ServiceSelector:   svc.Spec.Selector,
			Source:            "config",
		}
		if kind, name := providers.ResolveWorkload(snap, *svc); kind != "" {
			d.WorkloadKind, d.WorkloadName = kind, name
		}
		res.Detections = append(res.Detections, d)
		taken[Key(d)] = true
	}

	// 2. Providers add label/image-port detections, skipping duplicates.
	for _, p := range s.registry.All() {
		for _, d := range p.Detect(ctx, snap) {
			if taken[Key(d)] {
				continue
			}
			res.Detections = append(res.Detections, d)
			taken[Key(d)] = true
		}
	}

	sort.Slice(res.Detections, func(i, j int) bool {
		return res.Detections[i].Service < res.Detections[j].Service
	})

	// 3. Companion catalog + per-companion lifecycle state per detection
	// (config-hint detections get their catalog filled here too).
	for i := range res.Detections {
		d := &res.Detections[i]
		p, ok := s.registry.Get(d.Type)
		if !ok {
			continue
		}
		d.Companions = p.Companions()
		uptake := map[string]bool{}
		for ci := range d.Companions {
			status, err := s.companionStatus(ctx, cl, namespace, d.Type, d.Service, d.Companions[ci].ID)
			if err != nil {
				return Result{}, err
			}
			d.Companions[ci].Status = status
			d.Companions[ci].Running = status == providers.StatusRunning
			uptake[d.Companions[ci].ID] = status == providers.StatusRunning
		}
		res.CompanionUptake[Key(*d)] = uptake
	}

	return res, nil
}

func Key(d providers.Detection) string {
	return fmt.Sprintf("%s/%s:%d", d.Type, d.Service, d.Port)
}

func (s *Service) snapshot(ctx context.Context, cl client.Client, namespace string) (providers.Snapshot, error) {
	// Tolerate partial RBAC: the identity may have list permission on pods
	// but NOT on deployments/statefulsets/services. A Forbidden error on
	// any individual resource type is not fatal — we proceed with what we
	// CAN read. This matches the SSAR validation (which checks pods OR
	// deployments) and prevents the "validated but invisible in discovery"
	// gap where a namespace passes SSAR but snapshot() fails entirely.
	var svcList corev1.ServiceList
	if err := cl.List(ctx, &svcList, client.InNamespace(namespace)); err != nil {
		if !apierrors.IsForbidden(err) {
			return providers.Snapshot{}, err
		}
		// forbidden: proceed with empty services
	}
	var depList appsv1.DeploymentList
	if err := cl.List(ctx, &depList, client.InNamespace(namespace)); err != nil {
		if !apierrors.IsForbidden(err) {
			return providers.Snapshot{}, err
		}
		// forbidden: proceed with empty deployments
	}
	var stsList appsv1.StatefulSetList
	if err := cl.List(ctx, &stsList, client.InNamespace(namespace)); err != nil {
		if !apierrors.IsForbidden(err) {
			return providers.Snapshot{}, err
		}
		// forbidden: proceed with empty statefulsets
	}
	var podList corev1.PodList
	if err := cl.List(ctx, &podList, client.InNamespace(namespace)); err != nil {
		if !apierrors.IsForbidden(err) {
			return providers.Snapshot{}, err
		}
		// forbidden: proceed with empty pods
	}
	entry := s.cfg.Entry(namespace)
	return providers.Snapshot{
		Name:         namespace,
		Environment:  entry.Environment,
		Deployments:  deploymentsToObjects(depList.Items),
		StatefulSets: statefulSetsToObjects(stsList.Items),
		Services:     svcList.Items,
		Pods:         podList.Items,
	}, nil
}

func deploymentsToObjects(items []appsv1.Deployment) []metav1.Object {
	objs := make([]metav1.Object, len(items))
	for i := range items {
		v := items[i]
		objs[i] = &v
	}
	return objs
}

func statefulSetsToObjects(items []appsv1.StatefulSet) []metav1.Object {
	objs := make([]metav1.Object, len(items))
	for i := range items {
		v := items[i]
		objs[i] = &v
	}
	return objs
}

// calculatePodHealth summarizes the pod state of a namespace for the Apps
// page: every user-workload pod counts (the badge is running/total).
// Periscope's own companion pods (spawned inspector tools) are excluded —
// the badge reflects the application, not its tooling.
func (s *Service) calculatePodHealth(snap providers.Snapshot) *PodHealth {
	var pods []Pod
	running := 0
	for _, p := range snap.Pods {
		if p.Labels[providers.LabelManagedBy] == "periscope" {
			continue
		}
		// Check if pod is ready
		ready := false
		if p.Status.Phase == corev1.PodRunning {
			ready = true
			for _, c := range p.Status.ContainerStatuses {
				if !c.Ready {
					ready = false
					break
				}
			}
		}
		if ready {
			running++
		}
		pods = append(pods, Pod{
			Name:  p.Name,
			Ready: ready,
			Phase: string(p.Status.Phase),
		})
	}
	return &PodHealth{
		Running: running,
		Total:   len(pods),
		Pods:    pods,
	}
}

// companionStatus observes the real companion lifecycle: "" (no
// resources), "deploying" (resources exist, no Ready pod), "running"
// (≥1 pod Ready). "Running" means the pod is actually usable — the UI
// may only open the inspector in that state.
func (s *Service) companionStatus(ctx context.Context, cl client.Client, namespace, providerType, target, companionID string) (string, error) {
	match := client.MatchingLabels{
		providers.LabelManagedBy: "periscope",
		providers.LabelProvider:  providerType,
		providers.LabelTarget:    target,
		providers.LabelCompanion: companionID,
	}
	var svcs corev1.ServiceList
	if err := cl.List(ctx, &svcs, client.InNamespace(namespace), match); err != nil {
		return "", err
	}
	if len(svcs.Items) == 0 {
		return providers.StatusNotDeployed, nil
	}
	var pods corev1.PodList
	if err := cl.List(ctx, &pods, client.InNamespace(namespace), match); err != nil {
		// Cannot check pods (RBAC): resources exist → assume deploying.
		return providers.StatusDeploying, nil
	}
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.Status.Phase != corev1.PodRunning {
			continue
		}
		ready := true
		for _, c := range p.Status.ContainerStatuses {
			if !c.Ready {
				ready = false
				break
			}
		}
		if ready && len(p.Status.ContainerStatuses) > 0 {
			return providers.StatusRunning, nil
		}
	}
	return providers.StatusDeploying, nil
}
