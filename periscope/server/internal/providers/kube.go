// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package providers

import (
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Shared labels applied to all companion resources.
const (
	LabelManagedBy = "app.kubernetes.io/managed-by"
	LabelProvider  = "periscope.example.com/provider" // prefix domain: Q8 placeholder
	LabelTarget    = "periscope.example.com/target"
	LabelCompanion = "periscope.example.com/companion"
)

// Workload is a logical workload reference within a snapshot
// (companion doc §7: target Deployments/StatefulSets, never pods).
type Workload struct {
	Kind           string
	Name           string
	UID            string
	Labels         map[string]string // workload metadata labels
	TemplateLabels map[string]string // pod-template labels
	Containers     []corev1.Container
}

// HasLabel reports whether the companion label is set on either the
// workload's metadata or its pod template (metadata labels are the
// canonical spot per companion doc §8; templates cover Helm-style
// apps that only label the pod spec).
func (w Workload) HasLabel(key, value string) bool {
	if w.Labels[key] == value {
		return true
	}
	return w.TemplateLabels[key] == value
}

// WorkloadsOf returns all logical workloads in the snapshot.
func WorkloadsOf(snap Snapshot) []Workload {
	var out []Workload
	for _, o := range snap.StatefulSets {
		if t, ok := o.(*appsv1.StatefulSet); ok {
			out = append(out, Workload{
				Kind: "StatefulSet", Name: t.Name, UID: string(t.UID),
				Labels:         t.Labels,
				TemplateLabels: t.Spec.Template.Labels,
				Containers:     t.Spec.Template.Spec.Containers,
			})
		}
	}
	for _, o := range snap.Deployments {
		if d, ok := o.(*appsv1.Deployment); ok {
			out = append(out, Workload{
				Kind: "Deployment", Name: d.Name, UID: string(d.UID),
				Labels:         d.Labels,
				TemplateLabels: d.Spec.Template.Labels,
				Containers:     d.Spec.Template.Spec.Containers,
			})
		}
	}
	return out
}

// ResolveWorkload finds the logical workload behind a Service by matching
// its selector against workload pod-template labels, falling back to a
// name match.
func ResolveWorkload(snap Snapshot, svc corev1.Service) (kind, name string) {
	if len(svc.Spec.Selector) > 0 {
		for _, w := range WorkloadsOf(snap) {
			if matches(w.TemplateLabels, svc.Spec.Selector) {
				return w.Kind, w.Name
			}
		}
	}
	for _, w := range WorkloadsOf(snap) {
		if w.Name == svc.Name {
			return w.Kind, w.Name
		}
	}
	return "", ""
}

// OwnerReferenceFor returns an OwnerReference pointing at the named
// workload so Kubernetes garbage-collects companions with their target
// (companion doc §16, §45). Returns nil when the workload (or its UID) is
// unknown — callers then spawn without an owner and record that in the
// ledger.
func OwnerReferenceFor(snap Snapshot, kind, name string) *metav1.OwnerReference {
	for _, w := range WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name && w.UID != "" {
			return &metav1.OwnerReference{
				APIVersion:         "apps/v1",
				Kind:               w.Kind,
				Name:               w.Name,
				UID:                types.UID(w.UID),
				Controller:         boolPtr(true),
				BlockOwnerDeletion: boolPtr(true),
			}
		}
	}
	return nil
}

func matches(labels, selector map[string]string) bool {
	if len(labels) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}

func boolPtr(b bool) *bool { return &b }

// WorkloadPodLabels returns the pod-template labels for a logical
// workload (manifest match rules match against these).
func WorkloadPodLabels(snap Snapshot, kind, name string) map[string]string {
	for _, w := range WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name {
			return w.TemplateLabels
		}
	}
	return nil
}

// WorkloadImageMatches reports whether any container image of the
// workload contains substr (case-insensitive).
func WorkloadImageMatches(snap Snapshot, w Workload, substr string) bool {
	substr = strings.ToLower(substr)
	for _, c := range w.Containers {
		if strings.Contains(strings.ToLower(c.Image), substr) {
			return true
		}
	}
	return false
}

// FindWorkload returns a pointer to the logical workload (nil if absent).
func FindWorkload(snap Snapshot, kind, name string) *Workload {
	for _, w := range WorkloadsOf(snap) {
		if w.Kind == kind && w.Name == name {
			return &w
		}
	}
	return nil
}

// IsCompanion reports whether the workload is a Periscope-spawned
// companion (its own detection would recurse — excluded everywhere).
func (w Workload) IsCompanion() bool {
	if w.Labels[LabelManagedBy] == "periscope" {
		return true
	}
	return w.TemplateLabels[LabelManagedBy] == "periscope"
}
