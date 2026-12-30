<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Kubernetes (optional)

The `charts/ai4work` Helm chart deploys the same components as Docker Compose. Every
component is off by default; you turn on what you need in your own values file.

You need: a Kubernetes cluster, `kubectl` and Helm 3, and, for the images that are still
private, an image pull secret, see [images-and-access.md](images-and-access.md).

## 1. Create a namespace

Install one AI4Work release per namespace (the shared brokers have fixed names).

```bash
kubectl create namespace ai4work
```

## 2. Your site's configuration

Create ConfigMaps and Secrets from your local files. They never go into this
repository or into your values file.

SWS scenario files:

```bash
kubectl -n ai4work create configmap sws-config --from-file=./config/sws
```

Context-awareness config: on Kubernetes there is no automatic fill-in step. In a copy
outside the repository, fill in the RabbitMQ user, password and token yourself, and change
`server=rabbitmq` to `server=ai4work-rabbitmq` (the RabbitMQ Service name on Kubernetes).
Then store the whole folder as a Secret:

```bash
kubectl -n ai4work create secret generic context-awareness-config --from-file=/path/to/rendered/context-awareness
```

Semantic bus topics go in your values file (`kafka.topics`, same format as
`kafka-topics.txt`). Own bus artefacts: see the `artefacts` settings of the bus chart in
`charts/ai4work/charts/semantic-bus/values.yaml` (set them under `semanticBus:`).

## 3. Your values file

Copy [`charts/ai4work/values-example.yaml`](../charts/ai4work/values-example.yaml) to a
place **outside** this repository, for example `~/ai4work/my-values.yaml`, and edit it:

- turn components on with `<component>.enabled: true`;
- fill in `secrets:` for the components you enabled (letters and digits only, e.g.
  `openssl rand -hex 24`);
- point `configFrom` at the ConfigMaps and Secrets from step 2.

| Component | Values key | Needs |
|---|---|---|
| SWS | `sws` | `sws.configFrom.configMap`, `sws.args` naming your scenario file |
| Adapter | `swsAdapter` | `swsAdapter.env.SPRING_PROFILES_ACTIVE` |
| Bus-to-SWS bridge | `swsBusBridge` | `sws` and `semanticBus` on; its topics in `kafka.topics`, see [sws-bus-bridge.md](components/sws-bus-bridge.md#the-agriculture-scenario-end-to-end) |
| Semantic bus | `semanticBus` | `kafka.topics`; `semanticBus.enableRoutes` for a route that is off by default |
| Context awareness | `contextAwareness` | `secrets.rabbitmqPassword`, `contextAwareness.configFrom.secret` |
| LTA-SHARP | `ltaSharp` | a node with 10 GB+ memory (amd64); push its image to your registry first, see [building-images.md](building-images.md#on-kubernetes) |
| ARCH | `ltaArch` | an amd64 node; both images built and pushed to your registry, see [building-images.md](building-images.md#on-kubernetes) |
| Schedulers | `logisticsScheduler`, `manufacturingScheduler`, `healthcareScheduler` | an amd64 node; Kafka optional, see [the scheduler pages](components/logistics-scheduler.md#requests-through-kafka) |
| What-if tool | `whatIfUi`, `whatIfApi`, `whatIfGateway` | `secrets.postgresPassword`, `secrets.whatIfJwtSecret`, `whatIfApi.publicUrl`, `whatIfGateway.env.OLLAMA_URL` |
| Sign-in at the gateway | `gateway.auth`, `keycloak` | `secrets.authClientSecret`, `secrets.authCookieSecret`, `keycloak.adminPassword`, `keycloak.postgres.password`; see [gateway-sign-in.md](gateway-sign-in.md#on-kubernetes) |

Missing required settings stop the install with a message naming the setting.

Every simple component accepts the same settings (from `charts/ai4work/charts/component`):
`image`, `port`, `env`, `secretEnv`, `configFrom`, `persistence`, `nodeSelector`,
`resources`, `imagePullSecrets` and `ingress` (`enabled`, `className`, `host`, `path`).

## 4. Install

```bash
helm install ai4work charts/ai4work -n ai4work -f ~/ai4work/my-values.yaml
```

Check with `kubectl -n ai4work get pods`. Upgrade after changing values or pulling a
newer version of this repository with `helm upgrade ai4work charts/ai4work -n ai4work -f ~/ai4work/my-values.yaml`.

## Reaching the components

The gateway gives every component its own address, the same as with Compose:

```bash
kubectl -n ai4work port-forward svc/ai4work-gateway 8088:80
```

then open http://localhost:8088. To publish it under your own domain with one Ingress,
see [gateway.md](gateway.md#using-it-on-kubernetes).

Services are internal to the cluster. Open one directly for a quick look:

```bash
kubectl -n ai4work port-forward svc/ai4work-sws 8080:8080
```

To publish one, enable its Ingress (`<component>.ingress.enabled: true` and `host`).
Most components have no login: publish them only behind your own authentication and TLS,
or through the gateway with [sign-in](gateway-sign-in.md) on. A component's own Ingress
does not go through the gateway's sign-in.

Kafka is reachable inside the cluster only, at `ai4work-kafka:9092`, and only from pods
of this release (a NetworkPolicy blocks others, if your cluster enforces
NetworkPolicies). Systems outside the cluster need a site-specific setup (load balancer,
TLS and authentication) that this chart does not provide.

## Periscope

Periscope is installed separately, in its own namespace, from its own chart. It is not
part of the `ai4work` chart. Its code and chart are in the `periscope/` folder at the root
of this repository; the commands below run from `deployment/`.

Its chart uses the image `ghcr.io/ai4work-project/periscope:0.1.0`, published from
kit release v1.0.1. If you cannot pull it, or you changed the code, build it
and push it to a registry your cluster can pull from:

```bash
PERISCOPE_TAG=0.1.0 scripts/build-images.sh periscope
docker tag ghcr.io/ai4work-project/periscope:0.1.0 <your-registry>/periscope:0.1.0
docker push <your-registry>/periscope:0.1.0
```

```bash
kubectl create namespace periscope
```

```bash
helm install periscope ../periscope/deploy/chart/periscope -n periscope -f ~/ai4work/periscope-values.yaml \
  --set-file toolManifests.mongodb=../periscope/deploy/manifests/mongodb.yaml \
  --set-file toolManifests.postgresql=../periscope/deploy/manifests/postgresql.yaml \
  --set-file toolManifests.elasticsearch=../periscope/deploy/manifests/elasticsearch.yaml
```

In `periscope-values.yaml` (outside this repository):

- only if you built the image yourself: `image.repository` (`<your-registry>/periscope`)
  and `image.tag`;
- the host names for Periscope and its Keycloak (Ingress), matching your DNS;
- **your own passwords**: `auth.clientSecret`, `keycloak.adminPassword` and
  `keycloak.postgres.password` have no defaults, and the chart refuses to install
  without them. Use long random values, e.g. from `openssl rand -hex 32`;
- leave `keycloak.seedDemoUsers` off (it creates demo logins for local test clusters).
  Create users in the Keycloak admin console, which is not on the Ingress:
  `kubectl -n periscope port-forward svc/periscope-periscope-keycloak 8080:80`, then
  open `http://localhost:8080/admin` and sign in as `admin` with `keycloak.adminPassword`.
  Pick the realm **periscope**, then **Users → Add user**; on the user's **Credentials**
  tab, **Set password** with **Temporary** on, so the person chooses their own at first
  sign-in;
- the namespaces Periscope may inspect, e.g. `ai4work`.

The full list of settings is in [the chart's `values.yaml`](../../periscope/deploy/chart/periscope/values.yaml).
Users sign in through Keycloak and upload their own kubeconfig; Periscope can see only
what that kubeconfig allows.

How to use it once installed: [components/periscope.md](components/periscope.md#using-periscope).
