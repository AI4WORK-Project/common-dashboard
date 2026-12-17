<!--
SPDX-FileCopyrightText: 2026 Unparallel Innovation, Lda.
SPDX-License-Identifier: MIT
-->

# Periscope

One place to look inside a running application: Periscope discovers what a Kubernetes
namespace's workloads are made of and composes the matching set of embedded inspector
tools (mongo-express, Kibana, Adminer, Headlamp, Loki/Grafana, …) in one shell, behind
one authorizing proxy. Tools are **declaratively defined** (YAML manifests, hot-reloaded)
and **spawned on explicit user action** — nothing runs without a click.

## Architecture at a glance

```
                    ┌──────────────────────────────────────────────────┐
  Browser ────────▶ │  Periscope server (single Go binary)             │
    │ SPA           │  ┌──────────┐ ┌─────────┐ ┌────────┐ ┌─────────┐ │
    │ + iframes     │  │ OIDC/    │ │ session │ │ proxy  │ │ engine  │ │
    └───────────────┼─▶│ Keycloak │ │ store   │ │ (authz)│ │ (spawn) │ │
                    │  └──────────┘ └─────────┘ └────────┘ └─────────┘ │
                    │        kubeconfig store (per-user, 0600)          │
                    └───────┬───────────────────────────┬──────────────┘
                            │ acts AS THE USER          │ platform identity
                            ▼                           ▼
                ┌───────────────────────────┐   ┌─────────────────────┐
                │ target namespaces         │   │ platform namespace  │
                │ (workloads + companions)  │   │ (server, Keycloak,  │
                │                           │   │  headlamp, ...)     │
                └───────────────────────────┘   └─────────────────────┘
```

One identity principle runs through everything: **Periscope acts as the user** (their
uploaded kubeconfig), **the platform acts as itself** (its ServiceAccount) — each only
where it belongs. Cluster RBAC is the visibility gate; Periscope never widens it.

## Repository layout

```
periscope/
├── server/                 # Go backend (single binary)
│   └── cmd/server/main.go  # wiring: auth, discovery, engine, proxy, tools
│   └── internal/
│       ├── auth/           # OIDC (Keycloak; BFF-held tokens, never in JS)
│       ├── authz/          # deny-by-default grants → role resolution
│       ├── discovery/      # snapshot + detection (hints authoritative, then providers)
│       ├── engine/         # spawn/undeploy orchestration
│       ├── providers/      # Provider interface + registry + shared builders
│       │   ├── manifests/  # DECLARATIVE tools: schema, loader, hot-reloader
│       │   ├── mongodb/  postgres/  elasticsearch/   # native fallbacks (deprecated)
│       │   └── kube.go     # snapshot view (Services → logical workloads)
│       ├── proxy/          # authorizing proxy (session-gated, WebSocket-capable)
│       ├── resources/      # server-side apply helpers
│       ├── session/        # cookie sessions (in-memory; PVC-persisted kubeconfigs)
│       ├── tools/          # platform-namespace cluster tools
│       │   ├── headlamp/   # cluster view (per-user instances for BYO kubeconfigs)
│       │   ├── logs/       # log shipper (pods/log as the user) — ingestion for the diagnostics stack
│       │   ├── diagnostics/# per-user Loki+Grafana stack behind the Diagnostics page
│       │   └── metrics/    # per-user VictoriaMetrics store + metrics.k8s.io shipper
│       └── userclusters/   # uploaded-kubeconfig registry (validation via SSAR)
├── shell/                  # React + Vite SPA (Overview / Tools / Diagnostics pages)
├── config/example.yaml     # discovery config format reference
├── deploy/
│   ├── chart/periscope/    # the Helm chart (server + Keycloak + manifests)
│   ├── manifests/          # DECLARATIVE TOOL DEFINITIONS (see below)
│   └── demo/               # demo workloads (mongodb, postgres)
└── docs/                   # user manual
```

## Core flows

### 1. The user workflow (login → map → tools)

```
login (Keycloak OIDC)
   │
   ▼
upload kubeconfig (optional — see identities below)
   │  validated: parse → connectivity → SSAR access report
   │  stored server-side (0600), NEVER returned to the browser
   ▼
Overview page ── embedded Headlamp MAP (full-bleed, chrome hidden)
   │             runs as: per-user instance (user's kubeconfig mounted)
   │                     or shared instance (platform identity)
   │             shows: everything the running identity can see
   ▼
Tools page ──── catalogue per accessible namespace
                 detection: config hints (authoritative) → manifests → native
                 per tool: companions with lifecycle dots
   │
   ▼
Deploy (explicit click) → companion spawns in the TOOL's namespace
                          (as the user's identity; owner-linked GC)
   → 🟡 deploying → 🟢 running → Open (iframe via the session proxy)
```

### 2. Identity model — who acts where

| Identity | Where it's used | Rights needed |
|---|---|---|
| **User kubeconfig** (uploaded) | discovery, companion spawn/undeploy, log streaming, proxy dials | whatever the user has — RBAC gates everything |
| **Platform ServiceAccount** (`periscope`) | platform-namespace tool deploys, per-user headlamp spawn, tool-token minting in the platform ns | read/write in its own namespace |
| **Per-user headlamp instance** | the Overview map | runs WITH the user's kubeconfig — needs no extra RBAC; shows exactly what the user may see |

Per-user map instances are spawned automatically on kubeconfig upload
(Deployment + Secret + Service in the platform namespace — falling back to
the first user-writable namespace), proxied per-session, and deleted on
disconnect. The map URL follows the kubeconfig's context name
(`/plugins/headlamp/<ns>/c/<context>/map`).

**Namespace scoping for the map**: when the uploaded identity cannot
`list namespaces` cluster-wide, the server returns `namespaceScope` (the
platform's configured namespaces) and the frontend seeds it into
Headlamp's `allowedNamespaces` (same-origin localStorage) — the map then
draws exactly the platform-curated namespaces with **no cluster-wide
grant** (Headlamp v0.45 `allowedNamespaces`, PR #6759).

### 3. Discovery & namespace resolution

Three sources, strict precedence:

1. **Config hints** (`namespaces[].hints`) — authoritative: pin
   `type/service/port/credentialsSecret` when heuristics would guess
   wrong (e.g. a MongoDB whose credentials Secret has an unusual name).
2. **Provider match rules** — `label` (workload labels / service labels,
   strong) then `image-port` (image substring / well-known port,
   convenience — always surfaced with its source in the UI).
3. **Namespace enumeration** — the union of the cluster's namespaces (when
   the identity can list them) and the config's namespaces.

Everything is intersected with the user's real RBAC: config curation can
never make something visible that RBAC hides — it only makes sure
namespace *names* are known when the credential lacks the directory
permission.

## Companion tools: fully declarative

Tools are defined by **manifests** in `deploy/manifests/*.yaml` (spec §6.2,
implemented in `server/internal/providers/manifests/`). Adding a tool =
adding a file; the hot-reloader picks it up in ≤ ~60s. **No recompile.**

```yaml
id: mongodb
name: MongoDB
description: Document database
match:                                   # any rule matches; precedence:
  labels: {companions.example.com/type: mongodb}  #   label (strong)
  image: ["mongo"]                                 #   image substring (weak)
  ports: [27017]                                   #   well-known port (weak)
credentialsSecretGuess: "{{.Workload}}-credentials" # optional secret-name
                                                    # convention (mongo case)
companions:
  - id: admin-ui
    name: Mongo Express
    description: Administration UI for MongoDB
    kind: admin-ui                # admin-ui | metrics | logs (prod-gated)
    image: mongo-express:1.0.2    # pinned (loader warns on :latest)
    port: 8081
    pathMode: base-url            # base-url (Kibana/Headlamp-style) | strip (Adminer)
    basePathArg: false            # true ONLY for tools whose CLI takes -base-url=
    targetHostEnv: ME_CONFIG_MONGODB_SERVER   # env ← target service name
    targetPortEnv: ME_CONFIG_MONGODB_PORT     # env ← target service port
    credentialEnvs:               # env ← key from the DETECTED credentials secret
      - {env: ME_CONFIG_MONGODB_ADMINUSERNAME, key: username}
      - {env: ME_CONFIG_MONGODB_ADMINPASSWORD, key: password}
    env:                          # literals + {{.Host}}/{{.Port}}/{{.BasePath}} templates
      - {name: ME_CONFIG_BASICAUTH, value: "false"}
      - {name: ME_CONFIG_SITE_BASEURL, value: "{{.BasePath}}/"}
    probePath: /                  # readiness probe
    probePathMode: base           # base (under the base path) | root (as-is)
    resourceProfile: small        # small | medium | large
```

Shipping: `toolManifests` chart values (ConfigMap-mounted) or the manifests
directory + `--manifests-dir`. Broken manifests are rejected with a logged
reason and the previous version keeps serving; valid ones hot-reload.

### What every companion gets (code-enforced, not declarable)

| Guarantee | Mechanism |
|---|---|
| Credentials never transit Periscope or the browser | `secretRef` only — env references the target's existing Secret |
| Companion dies with its workload | OwnerReference → Kubernetes GC |
| Least-privilege network | NetworkPolicy: DNS + target service port only |
| Embedded only through the proxy | no direct exposure; session-checked |
| Production safety | `environment: production` denies admin-UI spawning |
| Convergent deploys | server-side apply, idempotent |

## Platform tools (live in the platform namespace)

| Tool | Purpose | Notes |
|---|---|---|
| **Headlamp** | the Overview cluster map | per-user instance per uploaded kubeconfig; shared fallback; chrome hidden in the iframe |
| **Diagnostics (Loki + Grafana)** | the Diagnostics page: container logs across ALL the user's namespaces | per-user Grafana + a **shared multitenant Loki** in the platform namespace (`auth_enabled`, per-user unguessable tenant IDs, server-side only); foreign-cluster kubeconfigs get their own full stack; server-side shipper streams `pods/log` as the user; provisioned home dashboard whose namespace filter is **baked from the user's access list** (custom variable, "All" = regex of exactly their namespaces; refreshed on new declarations); 72h retention |
| **VictoriaMetrics (metrics)** | pod CPU/memory history for the Headlamp plugin | per-USER store in a user-proxiable namespace; server-side shipper samples `metrics.k8s.io` as the user; the Headlamp plugin is seeded with its address (autoDetect off) |
| **Keycloak** | identity (bundled demo) | swap for the org IdP: `auth.enabled=false` + external issuer |

## Deployment

One chart, installed with your own values file (hosts, issuer, image):

```bash
helm upgrade --install periscope deploy/chart/periscope \
  --namespace periscope --create-namespace \
  --values my-periscope-values.yaml \
  --set-file toolManifests.mongodb=deploy/manifests/mongodb.yaml \
  --set-file toolManifests.postgresql=deploy/manifests/postgresql.yaml \
  --set-file toolManifests.elasticsearch=deploy/manifests/elasticsearch.yaml
#
# To keep it internal, restrict the Ingress to your networks, e.g. with a Traefik
# ipAllowList middleware: --set ingress.traefikMiddleware=<namespace>-<name>@kubernetescrd
#
# Exposure checklist (complete ALL before any shared or public use):
#   1. auth.clientSecret, keycloak.adminPassword, keycloak.postgres.password
#      have no defaults: the chart refuses to install without them. Use long
#      random values (openssl rand -hex 32), kept outside git.
#   2. Leave keycloak.seedDemoUsers off: it creates demo/admin/viewer logins
#      for local test clusters. Create real users in the Keycloak admin
#      console, which is not on the Ingress:
#        kubectl -n periscope port-forward svc/periscope-periscope-keycloak 8080:80
#   3. The login redirect leaves the app host — Keycloak
#      (keycloak.host) must be reachable by your users over
#      https with a valid cert, or nobody can sign in.
#   4. Posture reminder: no grants/roles yet (ledger 3) — any authenticated
#      realm user can act with whatever their identity allows.

```

Local development: k3d (`deploy/k3d/README.md`) + the Quickstart below.

## Security posture

- **Auth**: Keycloak OIDC (auth-code flow, tokens held server-side/BFF);
  sessions are server-side cookies (in-memory — Q2: external store)
- **Authorization**: deny-by-default; every embedded-tool route passes the
  session-checked proxy; the user's cluster RBAC is the data gate
- **Network**: exposure is the operator's choice — publish the Ingress behind TLS,
  or keep it internal with an ipAllowList (`ingress.traefikMiddleware`) — see Deployment
- **Kubeconfigs**: uploaded per user, stored 0600 server-side, never
  returned to the browser; validated at upload (SSAR)
- **Audit**: spawn/refusal decisions logged (spec D19 full audit trail = roadmap)

## Shortcut ledger (deliberate scaffolding — what to replace later)

1. **Config file replaces namespace label conventions** (spec Q8/B8) — the
   file is authoritative; labels and image/port matches are additional
   signals, surfaced with their source.
1a. **Adminer credentials** — Adminer reads credentials from its login form,
   not env; the secretRef is carried in the detection for the future
   auto-login path.
2. **Go engine without CRDs** — reconciliation *semantics* (provider
   registry, SSA, ownerRef GC, status conditions) without the CRD *surface*.
   Growing into the Companion Operator (kubebuilder + `Companion`/
   `CompanionPolicy`) is an extension, not a rewrite.
3. **No grants/roles yet** (spec D28 deferred) — the proxy checks sessions,
   not roles; it remains the only route to every embedded tool (§6.4.1).
4. **No audit events yet** (spec D19 deferred) — spawn/refusal decisions are
   logged to stdout as the precursor.
4b. **Bring-your-own-access** — users upload kubeconfigs; Periscope acts as
   that user with cluster RBAC as the gate. Kubeconfigs are plaintext 0600
   files for the MVP; encrypted storage / a secret manager is the real
   deployment shape.
4c. **Logs tool collector shape** — `pods/log` streaming from the server
   (namespaced, BYO-safe) instead of the spec's Phase 1 OTel DaemonSet;
   the DaemonSet supersedes this when the platform deploys centrally.
   The Diagnostics page's per-user Loki store is the same posture: its
   data model (per-user store + user-identity shipper) migrates to the
   central multitenant Loki in Phase 1 without UI changes.
4e. **Headlamp cluster-wide view** — best-effort ClusterRoleBinding at
   native-deploy time; superseded by the per-user headlamp model (map runs
   with the user's kubeconfig — no extra RBAC needed).
4f. **Declarative manifests are the primary path** — manifest providers
   shadow same-id native providers; native packages remain compiled as
   fallbacks for deployments without manifests (marked Deprecated). The
   manifest schema deliberately CANNOT express the security envelope —
   that stays code-enforced for every provider, declarative or native.

## Quickstart (local, k3d)

```bash
# cluster + demo workloads
k3d cluster create periscope-dev -p "80:80@loadbalancer"
kubectl apply -f deploy/demo/mongodb.yaml -n periscope-demo
kubectl apply -f deploy/demo/postgres.yaml -n periscope-demo

# platform (chart, local image). Generate the passwords once and keep them for
# later upgrades: Keycloak's database keeps the password it was first given.
CLIENT_SECRET="$(openssl rand -hex 32)"; KC_ADMIN_PW="$(openssl rand -hex 16)"; KC_DB_PW="$(openssl rand -hex 16)"
docker build -t periscope:0.1.0 .
k3d image import periscope:0.1.0 -c periscope-dev
helm upgrade --install periscope deploy/chart/periscope -n periscope \
  --create-namespace \
  --set image.repository=periscope --set image.tag=0.1.0 \
  --set imagePullSecret="" \
  --set auth.clientSecret="$CLIENT_SECRET" \
  --set keycloak.adminPassword="$KC_ADMIN_PW" \
  --set keycloak.postgres.password="$KC_DB_PW" \
  --set keycloak.seedDemoUsers=true \
  --set auth.issuer=http://keycloak.127.0.0.1.nip.io/realms/periscope \
  --set keycloak.host=keycloak.127.0.0.1.nip.io \
  --set ingress.host=periscope.127.0.0.1.nip.io

# frontend dev shell (optional; the image serves the built SPA)
cd shell && npm install && npm run dev
```

## Docs

- [`docs/manual.md`](docs/manual.md) — user and operator manual
- [Deploying Periscope with the AI4Work stack](../deployment/docs/components/periscope.md)
- `server/internal/providers/manifests/manifest.go` — the manifest schema (source of truth)
- `../periscope-specification-consolidated.md` — the full product spec
