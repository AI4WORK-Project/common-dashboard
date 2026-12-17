// SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
// SPDX-License-Identifier: MIT

// Package manifests implements declarative tool providers (spec §6.2):
// a tool type is defined by a YAML file loaded at startup, not compiled
// Go. Adding a tool = adding a file + a platform restart; no recompile.
//
// The manifest shape mirrors the Provider interface on purpose: the
// data-declarable parts (match rules, catalog entries, image, env,
// ports, probes) live in YAML; anything needing bespoke logic (token
// injection, unusual probes) stays a compiled provider. Security rules
// are NOT declarable — they are code-enforced for every provider,
// manifest or native: credentials only by secretRef, owner-linked
// lifecycle, proxy-only exposure, admin-UI env gating.
package manifests

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ToolManifest is the declarative definition of one tool type.
type ToolManifest struct {
	ID          string         `yaml:"id"`          // provider type, e.g. "redis"
	Name        string         `yaml:"name"`        // human name, e.g. "Redis"
	Description string         `yaml:"description"` // shown in the UI
	Match       MatchRule      `yaml:"match"`       // how to detect this tool
	Companions  []CompanionDef `yaml:"companions"`  // launchable catalog
	// CredentialsSecretGuess (optional): template for the credentials
	// secret name from the workload name, e.g. "{{.Workload}}-credentials".
	CredentialsSecretGuess string `yaml:"credentialsSecretGuess"`
}

// MatchRule describes when a Service/workload counts as this tool type.
// First matching rule wins; rules are additive (any that matches).
type MatchRule struct {
	// Labels match the WORKLOAD's labels (Deployment/StatefulSet pod
	// template), e.g. {app: redis}.
	Labels map[string]string `yaml:"labels"`
	// ServiceLabels match the Service's labels.
	ServiceLabels map[string]string `yaml:"serviceLabels"`
	// Image contains: workload container image substring (case-insensitive),
	// e.g. "redis".
	Image []string `yaml:"image"`
	// Ports: service ports that indicate this tool (with any image match),
	// e.g. [6379].
	Ports []int32 `yaml:"ports"`
}

// CredentialsSecretGuess: when a detection lacks an authoritative
// credentialsSecret (config hint), the discovery fills it from this
// template — "{{.Workload}}-credentials" is the mongo convention
// (workload mongo-0 → secret mongo-0-credentials). Detection metadata
// only; the secret itself must exist (companion doc §12).
func (m *ToolManifest) SecretNameFor(workload string) string {
	if m.CredentialsSecretGuess == "" {
		return ""
	}
	return strings.ReplaceAll(m.CredentialsSecretGuess, "{{.Workload}}", workload)
}

// CompanionDef is one launchable companion, fully declarative.
type CompanionDef struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Kind        string `yaml:"kind"` // admin-ui | metrics | logs
	// Image is pinned by the platform operator (never :latest in the
	// shipped manifests; the loader warns on it).
	Image    string `yaml:"image"`
	Port     int32  `yaml:"port"`     // container/service port
	PathMode string `yaml:"pathMode"` // "base-url" (keep full proxied path) | "strip" (default)
	// Env: literal values and secretRefs only. Secret refs are the ONLY
	// way credentials enter a companion (companion doc §12) — the loader
	// rejects manifests with credential-looking literals? No: it cannot
	// judge semantics; it enforces the SHAPE (valueFrom.secretKeyRef only
	// reads existing Secrets; literal values are visible in the manifest,
	// which is itself reviewed — same trust level as native code).
	Env []EnvDef `yaml:"env"`
	// Args: literal command args.
	Args []string `yaml:"args"`
	// TargetRef: how the companion reaches the target tool. Built from
	// the detection (service name + port) — the manifest declares which
	// env vars carry them.
	TargetHostEnv string `yaml:"targetHostEnv"` // env var receiving the target service DNS name
	TargetPortEnv string `yaml:"targetPortEnv"` // env var receiving the target service port
	// Probe: readiness probe path (http, on Port).
	ProbePath string `yaml:"probePath"`
	// ProbePathMode: "base" (probe under the tool's base path — the
	// mongo-express case) | "root" (default: path as-is).
	ProbePathMode string `yaml:"probePathMode"`
	// ResourceProfile: "small" (default) | "medium" | "large".
	ResourceProfile string `yaml:"resourceProfile"`
	// BasePathArg: the tool's CLI accepts the base path as `-base-url=`
	// (Headlamp-style). Default false: most tools take the base path via
	// env ({{.BasePath}} template) — an unexpected CLI arg crashes
	// entrypoint-script images (mongo-express case, verified).
	BasePathArg bool `yaml:"basePathArg"`
	// CredentialEnvs wire env vars from the DETECTION's credentials
	// secret (name comes from discovery/config hints, never the
	// manifest). The mongo-express case.
	CredentialEnvs []CredentialEnvDef `yaml:"credentialEnvs"`
}

// CredentialEnvDef: one env var fed from the detection's credentials
// secret (which key feeds which env var).
type CredentialEnvDef struct {
	Env string `yaml:"env"`
	Key string `yaml:"key"`
}

// EnvDef is one env var: literal or secretRef (mutually exclusive).
type EnvDef struct {
	Name   string `yaml:"name"`
	Value  string `yaml:"value"`  // literal
	Secret string `yaml:"secret"` // secretRef: secret name
	Key    string `yaml:"key"`    // secretRef: key within the secret
}

// validate enforces manifest sanity beyond YAML parsing.
func (m *ToolManifest) validate() error {
	if m.ID == "" {
		return fmt.Errorf("id is required")
	}
	if bad := nameSanitizer(m.ID); bad != nil {
		return fmt.Errorf("id %q: %v", m.ID, bad)
	}
	if len(m.Companions) == 0 {
		return fmt.Errorf("at least one companion is required")
	}
	seen := map[string]bool{}
	for _, c := range m.Companions {
		if c.ID == "" || c.Image == "" || c.Port == 0 {
			return fmt.Errorf("companion %q: id, image and port are required", c.ID)
		}
		if seen[c.ID] {
			return fmt.Errorf("duplicate companion id %q", c.ID)
		}
		seen[c.ID] = true
		switch c.Kind {
		case "admin-ui", "metrics", "logs", "":
		default:
			return fmt.Errorf("companion %q: unknown kind %q", c.ID, c.Kind)
		}
		for _, e := range c.Env {
			if e.Name == "" {
				return fmt.Errorf("companion %q: env name required", c.ID)
			}
			if (e.Value == "") == (e.Secret == "") {
				return fmt.Errorf("companion %q: env %q needs exactly one of value|secret", c.ID, e.Name)
			}
			if e.Secret != "" && e.Key == "" {
				return fmt.Errorf("companion %q: env %q secretRef needs a key", c.ID, e.Name)
			}
		}
		if strings.Contains(strings.ToLower(c.Image), ":latest") {
			// not fatal: dev manifests may use it; the loader warns
			fmt.Fprintf(os.Stderr, "manifests: WARNING companion %s/%s uses :latest — pin the image\n", m.ID, c.ID)
		}
	}
	return nil
}

func nameSanitizer(s string) error {
	if strings.ContainsAny(s, " /\\:") {
		return fmt.Errorf("must not contain spaces or path separators")
	}
	return nil
}

// LoadDir parses every *.yaml/*.yml file in dir into validated manifests,
// sorted by filename for determinism. Malformed files skip with an error
// report; valid ones load (partial failure must not take the platform
// down — the file is the deployment unit and is fixable in place).
func LoadDir(dir string) ([]*ToolManifest, []error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // no manifests dir = no declarative tools; fine
		}
		return nil, []error{err}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		l := strings.ToLower(e.Name())
		if strings.HasSuffix(l, ".yaml") || strings.HasSuffix(l, ".yml") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []*ToolManifest
	var errs []error
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		var m ToolManifest
		if err := yaml.Unmarshal(data, &m); err != nil {
			errs = append(errs, fmt.Errorf("%s: parse: %w", name, err))
			continue
		}
		if err := m.validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		out = append(out, &m)
	}
	return out, errs
}
