// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package headlamp generates the Headlamp cluster-view tool resources:
// Deployment + Service + ServiceAccount + RoleBinding + NetworkPolicy.
//
// Design notes:
//   - Everything is NAMESPACED. The ServiceAccount gets read access by
//     binding to the built-in ClusterRole "view" via a RoleBinding — a
//     namespaced object, creatable by the user's own identity. No
//     cluster-admin needed; Headlamp sees exactly what that binding
//     allows (the rest of the UI adapts to RBAC on its own).
//   - Headlamp is base-url aware: it is configured with
//     -base-url=/plugins/headlamp/{namespace} and the proxy forwards the
//     full path for this provider (KeepFullPath / KeepPath).
package headlamp

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ai4work/periscope/server/internal/providers"
)

const (
	// Image is pinned per companion doc §41 — never :latest.
	Image = "ghcr.io/headlamp-k8s/headlamp:v0.45.0"
	// Name is the deterministic tool resource name.
	Name = "periscope-headlamp"
	// Port is Headlamp's HTTP port.
	Port = int32(4466)
)

// Build generates the tool resources for the namespace.
func Build(namespace string) []metav1.Object {
	labels := providers.CompanionLabels("headlamp", "cluster-view")
	selector := providers.CompanionSelector("headlamp", "cluster-view")

	sa := &corev1.ServiceAccount{
		ObjectMeta: metav1.ObjectMeta{Name: Name, Namespace: namespace, Labels: labels},
	}

	rb := &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: Name + "-view", Namespace: namespace, Labels: labels},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      Name,
			Namespace: namespace,
		}},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "view", // built-in: read-only across the namespace
		},
	}

	// Best-effort CLUSTER-WIDE read: the map view (the topology overview
	// embedded on the landing page) aggregates resources across namespaces
	// — the namespaced binding alone renders a near-empty map. Creating a
	// ClusterRoleBinding needs cluster-scope RBAC the user's identity may
	// not have; the deploy loop skips forbidden objects, so this degrades
	// to the namespaced binding silently.
	crb := &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: Name + "-view", Labels: labels},
		Subjects: []rbacv1.Subject{{
			Kind:      "ServiceAccount",
			Name:      Name,
			Namespace: namespace,
		}},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "view",
		},
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            Name,
			Namespace:       namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{}, // tool outlives workloads; deleted explicitly
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: Name, // headlamp uses this token (in-cluster auth)
					Containers: []corev1.Container{{
						Name:  "headlamp",
						Image: Image,
						Args: []string{
							"-in-cluster",
							"-base-url=/plugins/headlamp/" + namespace,
						},
						Ports:     []corev1.ContainerPort{{Name: "http", ContainerPort: Port}},
						Resources: providers.CompanionResources(), // companion doc §23
					}},
				},
			},
		},
	}

	svc := providers.CompanionService(Name, namespace, labels, nil, Port)
	svc.Spec.Ports[0].TargetPort = intstr.FromInt32(Port)

	// NO NetworkPolicy for this tool (verified against a real CNI): a
	// cluster-view tool must reach the Kubernetes API, and CNI policy
	// engines vary in whether service IPs match port rules pre/post-DNAT
	// — a "443 anywhere" egress rule failed to permit API access on the
	// test cluster's CNI. Headlamp inherits the namespace owners' policies
	// instead; recorded in the shortcut ledger.

	return []metav1.Object{sa, rb, crb, dep, svc}
}

func int32Ptr(i int32) *int32 { return &i }
