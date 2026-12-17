// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

package manifests

import (
	"context"
	"fmt"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/ai4work/periscope/server/internal/providers"
)

// Provider is a Provider materialized from a ToolManifest. It reuses the
// shared companion builders (labels, naming, secretRef, NetworkPolicy,
// owner refs) so declarative tools get the exact same security envelope
// and lifecycle as native ones.
type Provider struct {
	m *ToolManifest
}

// SourceTag implements providers.TaggedSource: the manifest directory
// (all manifest providers reload as one set).
func (p *Provider) SourceTag() string { return "manifests" }

// NewProvider wraps a manifest as a Provider.
func NewProvider(m *ToolManifest) *Provider { return &Provider{m: m} }

// Type implements providers.Provider.
func (p *Provider) Type() string { return p.m.ID }

// Detect implements providers.Provider: any manifest match rule against
// the snapshot's workloads/services. Precedence mirrors native providers:
// label/service-label matches are "label" (strong), image/port matches
// are "image-port" (convenience).
func (p *Provider) Detect(_ context.Context, snap providers.Snapshot) []providers.Detection {
	var out []providers.Detection
	for i := range snap.Services {
		svc := &snap.Services[i]
		src := p.matchSource(snap, *svc)
		if src == "" {
			continue
		}
		// never detect our OWN companion services (a companion's workload
		// carries the companion label; its service would otherwise
		// re-detect as the tool itself — the redis/admin-ui recursion)
		if kind, name := providers.ResolveWorkload(snap, *svc); kind != "" {
			if w := providers.FindWorkload(snap, kind, name); w != nil && w.IsCompanion() {
				continue
			}
		}
		d := providers.Detection{
			Type:            p.m.ID,
			Namespace:       snap.Name,
			Service:         svc.Name,
			Port:            detectionPort(*svc, p.defaultPort()),
			Source:          src,
			ServiceSelector: svc.Spec.Selector,
		}
		if kind, name := providers.ResolveWorkload(snap, *svc); kind != "" {
			d.WorkloadKind, d.WorkloadName = kind, name
			// credentials secret from the manifest's guess template
			// (authoritative hints from the config file override this —
			// discovery's precedence handles it; we only fill when empty)
			if d.CredentialsSecret == "" {
				d.CredentialsSecret = p.m.SecretNameFor(name)
			}
		}
		out = append(out, d)
	}
	return out
}

// matchSource applies the manifest's match rules to one service.
func (p *Provider) matchSource(snap providers.Snapshot, svc corev1.Service) string {
	kind, name := providers.ResolveWorkload(snap, svc)
	var workloadLabels map[string]string
	if kind != "" {
		workloadLabels = providers.WorkloadPodLabels(snap, kind, name)
	}

	// strong: service labels
	if len(p.m.Match.ServiceLabels) > 0 && matchLabels(svc.Labels, p.m.Match.ServiceLabels) {
		return "label"
	}
	// strong: workload (pod template) labels
	if len(p.m.Match.Labels) > 0 && matchLabels(workloadLabels, p.m.Match.Labels) {
		return "label"
	}
	// convenience: image substring
	for _, img := range p.m.Match.Image {
		for _, w := range providers.WorkloadsOf(snap) {
			if w.Kind != kind || w.Name != name {
				continue
			}
			if providers.WorkloadImageMatches(snap, w, img) {
				return "image-port"
			}
		}
	}
	// convenience: known port
	port := servicePortOf(svc)
	for _, pt := range p.m.Match.Ports {
		if port == pt {
			return "image-port"
		}
	}
	return ""
}

func matchLabels(have, want map[string]string) bool {
	if len(want) == 0 {
		return false
	}
	for k, v := range want {
		if have[k] != v {
			return false
		}
	}
	return true
}

func detectionPort(svc corev1.Service, fallback int32) int32 {
	// the SERVICE's port is authoritative (it is what the companion
	// connects to); the manifest's companion port is only the UI hint
	// when the service declares none
	if p := servicePortOf(svc); p != 0 {
		return p
	}
	return fallback
}

func servicePortOf(svc corev1.Service) int32 {
	if len(svc.Spec.Ports) > 0 {
		return svc.Spec.Ports[0].Port
	}
	return 0
}

func (p *Provider) defaultPort() int32 {
	for _, c := range p.m.Companions {
		return c.Port
	}
	return 0
}

// Companions implements providers.Provider.
func (p *Provider) Companions() []providers.Companion {
	out := make([]providers.Companion, 0, len(p.m.Companions))
	for _, c := range p.m.Companions {
		out = append(out, providers.Companion{
			ID:          c.ID,
			Name:        c.Name,
			Description: c.Description,
			Kind:        c.Kind,
		})
	}
	return out
}

// BuildCompanion implements providers.Provider: Deployment + Service +
// NetworkPolicy from the manifest spec, with the standard security
// envelope (secretRef-only credentials, owner-linked GC, least-privilege
// egress). Identical shape to native providers' output.
func (p *Provider) BuildCompanion(_ context.Context, d providers.Detection, owner *metav1.OwnerReference, companionID string) ([]metav1.Object, error) {
	var def *CompanionDef
	for i := range p.m.Companions {
		if p.m.Companions[i].ID == companionID {
			def = &p.m.Companions[i]
			break
		}
	}
	if def == nil {
		return nil, fmt.Errorf("unknown companion %q for %s", companionID, p.m.ID)
	}
	if d.Service == "" || d.Port == 0 {
		return nil, fmt.Errorf("detection %s/%s: service and port required", d.Namespace, d.WorkloadName)
	}

	labels := providers.CompanionLabels(p.m.ID, d.Service)
	labels[providers.LabelCompanion] = def.ID
	selector := providers.CompanionSelector(p.m.ID, d.Service)
	name := providers.CompanionName(d.Service, def.ID)

	basePath := "/plugins/" + p.m.ID + "/" + d.Namespace
	tpl := map[string]string{
		"Host":     d.Service,
		"Port":     fmt.Sprintf("%d", d.Port),
		"BasePath": basePath,
	}
	env := make([]corev1.EnvVar, 0, len(def.Env)+len(def.CredentialEnvs)+2)
	if def.TargetHostEnv != "" {
		env = append(env, corev1.EnvVar{Name: def.TargetHostEnv, Value: d.Service})
	}
	if def.TargetPortEnv != "" {
		env = append(env, corev1.EnvVar{Name: def.TargetPortEnv, Value: fmt.Sprintf("%d", d.Port)})
	}
	for _, e := range def.Env {
		if e.Secret != "" {
			env = append(env, corev1.EnvVar{Name: e.Name, ValueFrom: providers.SecretRef(e.Secret, e.Key)})
		} else {
			env = append(env, corev1.EnvVar{Name: e.Name, Value: expand(e.Value, tpl)})
		}
	}
	// credential wiring from the DETECTION's secret (mongo case): the
	// manifest declares only which env var receives which key
	for _, ce := range def.CredentialEnvs {
		if d.CredentialsSecret == "" {
			return nil, fmt.Errorf("companion %s: credentialEnv %q needs the detection to carry a credentialsSecret (config hint or discovery)", def.ID, ce.Env)
		}
		env = append(env, corev1.EnvVar{Name: ce.Env, ValueFrom: providers.SecretRef(d.CredentialsSecret, ce.Key)})
	}

	dep := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       d.Namespace,
			Labels:          labels,
			OwnerReferences: providers.OwnerRefs(owner),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(1),
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:           def.ID,
						Image:          def.Image,
						Env:            env,
						Args:           def.Args,
						Ports:          []corev1.ContainerPort{{ContainerPort: def.Port}},
						Resources:      providers.CompanionResources(),
						ReadinessProbe: probeFor(def, basePath),
					}},
				},
			},
		},
	}
	// base-url-aware tools whose CLI takes -base-url= (Headlamp-style)
	// get it as an arg; env-based tools use the {{.BasePath}} template.
	// (Verified: an unexpected CLI arg crashes entrypoint-script images
	// — mongo-express — so the arg is strictly opt-in.)
	if p.pathMode(def) == "base-url" && def.BasePathArg {
		dep.Spec.Template.Spec.Containers[0].Args = append(
			dep.Spec.Template.Spec.Containers[0].Args, "-base-url="+basePath)
	}
	// resource profile
	dep.Spec.Template.Spec.Containers[0].Resources = resourceProfile(def.ResourceProfile)

	svc := providers.CompanionService(name, d.Namespace, labels, owner, def.Port)
	netpol := providers.CompanionNetworkPolicy(name, d.Namespace, labels, owner, d.ServiceSelector, d.Port)
	return []metav1.Object{dep, svc, netpol}, nil
}

// pathMode normalizes the declared mode; "" and "strip" behave the same.
func (p *Provider) pathMode(c *CompanionDef) string {
	return strings.ToLower(string(c.PathMode))
}

// PathModeAware implements the optional interface: base-url companions
// keep their full proxied path (Kibana/Headlamp semantics).
func (p *Provider) KeepFullPath() bool {
	for i := range p.m.Companions {
		if p.pathMode(&p.m.Companions[i]) == "base-url" {
			return true
		}
	}
	return false
}

// argsOrNil: nil (not []) so the image's default CMD survives when the
// manifest declares no args (mongo-express's entrypoint execs CMD).
func argsOrNil(a []string) []string {
	if len(a) == 0 {
		return nil
	}
	return a
}

// expand replaces {{.Name}} occurrences with the build context values.
func expand(v string, tpl map[string]string) string {
	for k, val := range tpl {
		v = strings.ReplaceAll(v, "{{."+k+"}}", val)
	}
	return v
}

// probeFor builds the readiness probe. Base-url tools serving their UI
// AT the base path probe the base path (mongo-express: "/" is 404 under
// a base-url by design); ProbePathMode "root" uses the path as-is.
func probeFor(c *CompanionDef, basePath string) *corev1.Probe {
	path := c.ProbePath
	if path == "" {
		path = "/"
	}
	switch strings.ToLower(c.ProbePathMode) {
	case "base":
		path = basePath + path
	case "root", "":
		// as-is
	}
	return &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{Path: path, Port: intstr.FromInt32(c.Port)},
		},
		InitialDelaySeconds: 5,
		PeriodSeconds:       5,
		FailureThreshold:    15, // slow starters (Kibana) may override via profile below
	}
}

// resourceProfile maps the manifest's coarse knob onto the platform's
// resource tiers (per-container tuning stays platform-owned).
func resourceProfile(name string) corev1.ResourceRequirements {
	switch strings.ToLower(name) {
	case "medium":
		return corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("200m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		}
	case "large":
		return corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("1Gi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("2Gi")},
		}
	default: // small
		return providers.CompanionResources()
	}
}

func int32Ptr(i int32) *int32 { return &i }
