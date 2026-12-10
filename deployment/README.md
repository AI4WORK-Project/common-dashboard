# AI4Work deployment

Deploy the AI4Work components you choose on your own machine or server, with
**Docker Compose** (main path) or **Kubernetes** (optional, Helm).

You pick the components in one file (`.env`) and start them with one command.
Shared services (Kafka, RabbitMQ, Postgres) start on their own when a component you
picked needs them. Your site's own configuration stays on your machine: this
repository contains no pilot or site data.

## Components

| Component | Profile | What it does | Web address (default) | Status |
|---|---|---|---|---|
| [Sliding Work Sharing](docs/components/sws.md) | `sws` | Decides how much autonomy a machine gets in a work situation | http://localhost:8080 | ready |
| [Pilot-to-SWS adapter](docs/components/sws-adapter.md) | `sws-adapter` | Translates a scenario's own data format to SWS and back (starts SWS too) | http://localhost:8081 | ready |
| [Semantic message bus](docs/components/semantic-bus.md) | `semantic-bus` | Turns Kafka messages into validated, ontology-typed JSON-LD | http://localhost:8082 (admin) | image pending |
| [Context awareness](docs/components/context-awareness.md) | `context-awareness` | Monitors data sources and publishes context events | — | image pending |
| [LTA-SHARP planner](docs/components/lta-sharp.md) | `lta-sharp` | Optimal human-robot task plans (PRISM) | http://localhost:8001 | image pending |
| [ARCH planner](docs/components/lta-arch.md) | `lta-arch` | Verified, adaptable task plans with explanations | http://localhost:8002 | image pending |
| [What-if tool](docs/components/what-if-tool.md) | `what-if-tool` | Compare alternative scenarios, with optional AI assistance | http://localhost:8090 | image pending |
| [Periscope](docs/components/periscope.md) | — (Kubernetes only) | Inspect what runs in a Kubernetes namespace | — | public release pending |
| [Digital Twin Management System](docs/components/dtms.md) | — | — | — | not yet deployable |

**image pending** means the deployment files and docs are here, but the component's
team has not published a container image yet. See [docs/versions.md](docs/versions.md).

## Before you start

- Docker Engine or Docker Desktop with **Docker Compose 2.20 or newer**
  (`docker compose version`).
- Enough memory for what you pick: most components need under 1 GB; the LTA-SHARP
  planner needs **8 GB or more** (up to 32 GB for large scenarios).
- While the AI4Work images are private, a GitHub login for pulling them: see
  [docs/images-and-access.md](docs/images-and-access.md).

## Quick start (Docker Compose)

1. Get the repository and go into its `deployment` folder.

   ```bash
   git clone https://github.com/AI4WORK-Project/common-dashboard.git
   cd common-dashboard/deployment
   ```

   Every command below runs from this `deployment` folder.

2. Create your deployment plan from the example.

   ```bash
   cp .env.example .env
   ```

   On Windows PowerShell:

   ```powershell
   Copy-Item .env.example .env
   ```

3. Edit `.env`: list the components you want in `COMPOSE_PROFILES`, and fill in the
   secrets those components need (the file says which). Generate passwords with, for
   example, `openssl rand -hex 24`. See [docs/choosing-components.md](docs/choosing-components.md).

4. Start them.

   ```bash
   docker compose up -d
   ```

Check that everything runs with `docker compose ps`, read a component's logs with
`docker compose logs <service>`, and stop everything with `docker compose down`
(your data volumes are kept).

The first start uses the bundled sample configuration (`examples/default`). To use
your site's own configuration, see [docs/pilot-configuration.md](docs/pilot-configuration.md).

## Documentation

| I want to… | Read |
|---|---|
| Choose components and understand every setting in `.env` | [docs/choosing-components.md](docs/choosing-components.md) |
| Use my site's own configuration files | [docs/pilot-configuration.md](docs/pilot-configuration.md) |
| Deploy on Kubernetes | [docs/kubernetes.md](docs/kubernetes.md) |
| Get access to the images | [docs/images-and-access.md](docs/images-and-access.md) |
| See which versions are tested together | [docs/versions.md](docs/versions.md) |
| Upgrade | [docs/upgrading.md](docs/upgrading.md) |
| Fix a problem | [docs/troubleshooting.md](docs/troubleshooting.md) |
| Add a new component to this repository | [docs/adding-a-component.md](docs/adding-a-component.md) |

## Security in short

- Every port listens on **this machine only** (`127.0.0.1`) until you set
  `BIND_ADDRESS` in `.env`. Most components have no login of their own: before opening
  them to a network, read [docs/troubleshooting.md](docs/troubleshooting.md#opening-the-stack-to-other-machines).
- Secrets live only in `.env` (never committed; `.gitignore` covers it).
- Never commit site configuration: `config/` is ignored by Git for that reason.

## Licence

MIT, see [LICENSE](LICENSE). Each component is distributed under its own licence.
