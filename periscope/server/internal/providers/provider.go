// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package providers defines the Provider interface (companion doc §17, in
// its native language) and the registry that keeps tool-specific logic out
// of the core engine. New tools are additions, not refactors.
package providers

import (
	"context"
	"sort"
	"sync"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Companion is one launchable addition to a detected tool (companion doc
// §5): administration UIs, metrics exporters, etc. The user picks which
// ones to deploy; nothing is launched automatically.
// Companion lifecycle statuses (filled by discovery per namespace).
const (
	StatusNotDeployed = ""
	StatusDeploying   = "deploying" // resources exist, pod not Ready yet
	StatusRunning     = "running"   // at least one pod Ready
)

type Companion struct {
	ID          string `json:"id"`          // e.g. "admin-ui", "metrics"
	Name        string `json:"name"`        // e.g. "Mongo Express"
	Description string `json:"description"` // human one-liner
	Kind        string `json:"kind"`        // "admin-ui" (gated in prod) | "metrics"
	// Status is the observed lifecycle: "running" (a pod is Ready),
	// "deploying" (resources applied, pod not Ready yet), or "" (absent).
	Status  string `json:"status"`
	Running bool   `json:"running"` // convenience: Status == "running"
}

// Detection describes one discovered candidate workload for a provider type.
type Detection struct {
	Type              string `json:"type"`
	Namespace         string `json:"namespace"`
	Service           string `json:"service"`
	Port              int32  `json:"port"`
	CredentialsSecret string `json:"credentialsSecret,omitempty"`
	WorkloadKind      string `json:"workloadKind,omitempty"` // Deployment | StatefulSet
	WorkloadName      string `json:"workloadName,omitempty"`
	// ServiceSelector is the target Service's pod selector, used by
	// companion NetworkPolicies for least-privilege egress (companion §22).
	ServiceSelector map[string]string `json:"serviceSelector,omitempty"`
	// Companions is the tool's launchable catalog with per-namespace
	// running state — filled by discovery (the UI renders this list).
	Companions []Companion `json:"companions"`
	// Source records the discovery precedence per companion doc §8:
	// "config" (authoritative file hint) > "label" (explicit workload
	// labels) > "image-port" (convenience match; ambiguous, surfaced —
	// never guessed silently in the UI).
	Source string `json:"source"`
}

// Snapshot is the platform-neutral per-namespace view the engine detects
// against. Targets are logical workloads and Services, never pods.
type Snapshot struct {
	Name         string
	Environment  string
	Deployments  []metav1.Object // *appsv1.Deployment
	StatefulSets []metav1.Object // *appsv1.StatefulSet
	Services     []corev1.Service
	Pods         []corev1.Pod
}

// Provider implements detection and companion generation for one tool type.
type Provider interface {
	Type() string

	// Detect reports candidate workloads for this provider in the snapshot.
	Detect(ctx context.Context, snap Snapshot) []Detection

	// Companions is the launchable catalog for this tool type — what the
	// landing page offers the user to deploy (per companion, explicitly).
	Companions() []Companion

	// BuildCompanion generates the resources (Deployment, Service,
	// NetworkPolicy) for ONE companion of a detection. owner points at
	// the target workload so Kubernetes garbage-collects the companion
	// when the workload disappears (companion doc §16, §45).
	BuildCompanion(ctx context.Context, d Detection, owner *metav1.OwnerReference, companionID string) ([]metav1.Object, error)
}

// CompanionByID returns the catalog entry for companionID.
func CompanionByID(list []Companion, id string) (Companion, bool) {
	for _, c := range list {
		if c.ID == id {
			return c, true
		}
	}
	return Companion{}, false
}

// PathModeAware is an optional Provider capability: declaring that its
// companion is configured to serve under its full proxied path (a
// base-url-aware tool), so the proxy must forward the original request
// path instead of stripping the /plugins/{provider} prefix. Providers
// without this capability get the default strip-to-rest behaviour
// (tools whose assets are absolute from the companion root, e.g. Adminer).
type PathModeAware interface {
	KeepFullPath() bool
}

// Registry holds all registered providers.
type Registry struct {
	mu     sync.RWMutex
	byType map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{byType: map[string]Provider{}}
}

// ReplaceProvider set: unregister every provider with a source tag
// (used by the manifest reloader) then register the new set. Native
// providers are untouched.
func (r *Registry) SetTagged(tag string, ps []Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for t, p := range r.byType {
		if tp, ok := p.(TaggedSource); ok && tp.SourceTag() == tag {
			delete(r.byType, t)
		}
	}
	for _, p := range ps {
		r.byType[p.Type()] = p
	}
}

// TaggedSource marks providers created from an external source (e.g.
// manifest files) so the reloader can replace exactly that set.
type TaggedSource interface {
	SourceTag() string
}

func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byType[p.Type()] = p
}

func (r *Registry) Get(t string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byType[t]
	return p, ok
}

// All returns every registered provider, ordered by type for stable output.
func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Provider, 0, len(r.byType))
	for _, p := range r.byType {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type() < out[j].Type() })
	return out
}

// Types returns the registered provider types, sorted for stable output.
func (r *Registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.byType))
	for t := range r.byType {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
