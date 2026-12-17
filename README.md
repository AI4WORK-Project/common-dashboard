<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# AI4Work common dashboard

Everything needed to run the AI4Work platform's components on your own machine or server.
You choose which components to run, and start them with Docker Compose or, optionally, on
Kubernetes with Helm. AI4Work pilots and any other organisation can use it. This repository
holds no pilot or site data: you add your own configuration when you deploy.

## What is in this repository

| Folder | What it holds |
|---|---|
| [`deployment/`](deployment) | One deployment for all AI4Work components: Docker Compose files with one profile per component, an umbrella Helm chart, an API gateway that gives each component its own address, and scripts to build images from source. |
| [`deployment/docs/`](deployment/docs) | How to choose components, configure your site, run on Kubernetes, add your own components to the gateway, build images, upgrade and troubleshoot. |
| [`periscope/`](periscope) | Source code of Periscope, a web tool to inspect what runs in Kubernetes namespaces, with its own Helm chart. |
| [`LICENSE`](LICENSE), [`LICENSES/`](LICENSES), [`REUSE.toml`](REUSE.toml) | Licence texts. Every file states its licence ([REUSE](https://reuse.software) compliant). |

### Components you can deploy

| Component | What it does |
|---|---|
| Sliding Work Sharing | Decides how much autonomy a machine gets in a work situation |
| Pilot-to-SWS adapter | Translates a scenario's own data format to Sliding Work Sharing and back |
| Semantic message bus | Turns Kafka messages into validated, ontology-typed JSON-LD |
| Context awareness | Monitors data sources and publishes context events |
| LTA-SHARP planner | Optimal human-robot task plans (PRISM) |
| ARCH planner | Verified, adaptable task plans with explanations |
| What-if tool | Compares alternative scenarios, with optional AI assistance |
| Periscope | Inspects what runs in a Kubernetes namespace (Kubernetes only) |

Shared services (Kafka, RabbitMQ, Postgres) start on their own when a component needs them.
Each component's page is listed in the [deployment guide](deployment/README.md#components).

## Getting started

- **Deploy the components:** [deployment/README.md](deployment/README.md), with a quick start for
  Docker Compose and a [Kubernetes guide](deployment/docs/kubernetes.md).
- **Reach them through one entry point:** [the API gateway](deployment/docs/gateway.md).
- **Periscope:** [its README](periscope/README.md), [user manual](periscope/docs/manual.md), and
  [how to install it alongside the AI4Work components](deployment/docs/kubernetes.md#periscope).

## Licence

MIT, see [LICENSE](LICENSE). Some files have their own copyright holders; each file's header,
or [REUSE.toml](REUSE.toml), says which.

## Funding

This software was developed in AI4Work, a Horizon Europe project funded by the European Union
under grant agreement No 101135990.

Funded by the European Union. Views and opinions expressed are however those of the author(s)
only and do not necessarily reflect those of the European Union or the granting authority.
Neither the European Union nor the granting authority can be held responsible for them.
