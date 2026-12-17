// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package providers

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// Shared companion resource builders used by all providers: consistent
// labels, naming, credentials-by-reference and NetworkPolicy shape
// (companion doc §19/§22/§23). Adding a provider means adding a detect +
// resource-generation file, not new plumbing.

// CompanionLabels returns the standard label set for one companion.
func CompanionLabels(providerType, target string) map[string]string {
	return map[string]string{
		LabelManagedBy: "periscope",
		LabelProvider:  providerType,
		LabelTarget:    target,
	}
}

// CompanionSelector returns the pod-selector label set for one companion.
func CompanionSelector(providerType, target string) map[string]string {
	return map[string]string{LabelProvider: providerType, LabelTarget: target}
}

// CompanionName is the deterministic companion resource name.
func CompanionName(target, component string) string {
	return target + "-" + component
}

// CompanionService is the standard companion ClusterIP Service.
func CompanionService(name, namespace string, labels map[string]string, owner *metav1.OwnerReference, port int32) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels, OwnerReferences: OwnerRefs(owner)},
		Spec: corev1.ServiceSpec{
			Selector: CompanionSelector(labels[LabelProvider], labels[LabelTarget]),
			Ports:    []corev1.ServicePort{{Name: "http", Port: port, TargetPort: *IntOrStr(port)}},
		},
	}
}

// CompanionEgressRules builds the least-privilege egress set: DNS only,
// plus the target Service's port when its pod selector is known
// (companion doc §22). Without a selector the target rule is omitted —
// a visible failure (companion can't reach the DB), not a silently
// broadened policy.
func CompanionEgressRules(targetSelector map[string]string, targetPort int32) []networkingv1.NetworkPolicyEgressRule {
	rules := []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": "kube-system"}},
		}},
		Ports: []networkingv1.NetworkPolicyPort{
			{Port: IntOrStr(53), Protocol: ProtoPtr("UDP")},
			{Port: IntOrStr(53), Protocol: ProtoPtr("TCP")},
		},
	}}
	if len(targetSelector) > 0 {
		rules = append(rules, networkingv1.NetworkPolicyEgressRule{
			To:    []networkingv1.NetworkPolicyPeer{{PodSelector: &metav1.LabelSelector{MatchLabels: targetSelector}}},
			Ports: []networkingv1.NetworkPolicyPort{{Port: IntOrStr(targetPort)}},
		})
	}
	return rules
}

// CompanionNetworkPolicy is the standard companion NetworkPolicy.
// Ingress is open during MVP development (shortcut ledger — the proxy
// runs on the developer host); tighten to shell-only pods in-cluster.
func CompanionNetworkPolicy(name, namespace string, labels map[string]string, owner *metav1.OwnerReference, targetSelector map[string]string, targetPort int32) *networkingv1.NetworkPolicy {
	return &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels, OwnerReferences: OwnerRefs(owner)},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{
				LabelProvider: labels[LabelProvider], LabelTarget: labels[LabelTarget],
			}},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeEgress, networkingv1.PolicyTypeIngress},
			Egress:      CompanionEgressRules(targetSelector, targetPort),
			Ingress:     []networkingv1.NetworkPolicyIngressRule{{}},
		},
	}
}

// SecretRef builds a value-from reference: credentials stay in the Secret,
// by name only (companion doc §12).
func SecretRef(secret, key string) *corev1.EnvVarSource {
	return &corev1.EnvVarSource{
		SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: secret},
			Key:                  key,
		},
	}
}

// OwnerRefs wraps a single owner reference.
func OwnerRefs(owner *metav1.OwnerReference) []metav1.OwnerReference {
	if owner == nil {
		return nil
	}
	return []metav1.OwnerReference{*owner}
}

// IntOrStr is a pointer helper for NetworkPolicy ports.
func IntOrStr(i int32) *intstr.IntOrString {
	s := intstr.FromInt32(i)
	return &s
}

// ProtoPtr is a pointer helper for protocols.
func ProtoPtr(p string) *corev1.Protocol {
	proto := corev1.Protocol(p)
	return &proto
}

// CompanionResources returns conservative default requests/limits
// (companion doc §23).
func CompanionResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("50m"),
			corev1.ResourceMemory: resource.MustParse("64Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("500m"),
			corev1.ResourceMemory: resource.MustParse("256Mi"),
		},
	}
}
