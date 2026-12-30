<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Choosing components

Your deployment plan is the `.env` file (copied from `.env.example`). It is the only
file you edit for a standard deployment.

## Pick the components

List the profiles you want, separated by commas, in `COMPOSE_PROFILES`:

```dotenv
COMPOSE_PROFILES=sws-adapter,semantic-bus
```

| Profile | Also starts | Needs in `.env` |
|---|---|---|
| `sws` | — | `SWS_SCENARIO` |
| `sws-adapter` | `sws` | `SWS_SCENARIO`, `SWS_ADAPTER_PROFILE` |
| `sws-bus-bridge` | `sws`; add `semantic-bus` | `SWS_SCENARIO`; the `SWS_BUS_BRIDGE_*` settings for a scenario other than agriculture |
| `semantic-bus` | `kafka`, `kafka-topics` | `KAFKA_EXTERNAL_PASSWORD` if your own systems publish to Kafka |
| `context-awareness` | `rabbitmq`, `context-awareness-config` | `RABBITMQ_PASSWORD`, `CONTEXT_AWARENESS_TOKEN` |
| `lta-sharp` | — | (optional) `LTA_SHARP_JAVA_MEM` |
| `lta-arch` | `lta-arch-adaptation` | (optional) `OLLAMA_URL`, for plan explanations |
| `what-if-tool` | `postgres`, `what-if-api`, `what-if-ui`, `what-if-gateway` | `POSTGRES_PASSWORD`, `WHATIF_JWT_SECRET`, `WHATIF_PUBLIC_URL`, `OLLAMA_URL` |
| `logistics-scheduler` | — | — (optional) `LOGISTICS_SCHEDULER_KAFKA_TOPIC`, with `semantic-bus` |
| `manufacturing-scheduler` | — | — (optional) `MANUFACTURING_SCHEDULER_KAFKA_TOPIC`, with `semantic-bus` |
| `healthcare-scheduler` | — | — (optional) `HEALTHCARE_SCHEDULER_KAFKA_TOPIC`, with `semantic-bus` |
| `gateway-auth` | — | `GATEWAY_AUTH=on`, `AUTH_CLIENT_SECRET`, `AUTH_COOKIE_SECRET`; see [gateway sign-in](gateway-sign-in.md) |
| `keycloak` | `keycloak-db` | `KEYCLOAK_ADMIN_PASSWORD`, `KEYCLOAK_DB_PASSWORD`, `AUTH_CLIENT_SECRET` |

A secret is required only when a component that uses it is selected. If one is
missing, that component stops at start and its log says which setting to fill in
(`docker compose logs <service>`).

**Passwords and tokens:** use letters and digits only (for example
`openssl rand -hex 24`). Some components put them inside XML or URLs, where
characters like `& < > " @ :` would break the configuration.

## Resources

| Component | Memory (about) | Notes |
|---|---|---|
| sws, sws-adapter | 0.5 GB each | amd64 image; runs emulated (slower) on Apple Silicon |
| semantic-bus + Kafka | 1.5 GB + 1 GB | |
| context-awareness + RabbitMQ | 0.5 GB + 0.3 GB | |
| lta-sharp | 8–32 GB | amd64 only; set `LTA_SHARP_JAVA_MEM` |
| lta-arch | 1–2 GB | |
| what-if-tool + Postgres | 1 GB | AI features need an Ollama you run yourself |
| logistics-, manufacturing-, healthcare-scheduler | 0.2–0.3 GB each | measured with their sample problems; larger problems need more. amd64 only; emulated on Apple Silicon |

## Every setting in `.env`

### Components and site

| Setting | Default | Meaning |
|---|---|---|
| `COMPOSE_PROFILES` | (empty) | Components to run, see above |
| `BIND_ADDRESS` | `127.0.0.1` | Address every published port listens on. `127.0.0.1` = this machine only. `0.0.0.0` = all networks: read [opening the stack](troubleshooting.md#opening-the-stack-to-other-machines) first |
| `CONFIG_DIR` | `./examples/default` | Folder with your site's configuration, see [pilot-configuration.md](pilot-configuration.md) |
| `SWS_SCENARIO` | `default` | SWS reads `CONFIG_DIR/sws/application-<SWS_SCENARIO>.yml` |
| `SWS_ADAPTER_PROFILE` | (empty) | The adapter's scenario: `logistics-real-time-adaption`, `healthcare-shift-replacement`, `education-course-adjustment` or `recommendation-review` |
| `SEMBUS_ENABLE_ROUTES` | (empty) | Routes shipped with the bus but off, to switch on, comma-separated, e.g. `agriculture-box-transport` (bus 1.1.0 or later). Create their topics first, see [semantic-bus.md](components/semantic-bus.md#routes-shipped-with-the-bus) |
| `SWS_BUS_BRIDGE_INPUT_TOPIC`, `SWS_BUS_BRIDGE_OUTPUT_TOPIC`, `SWS_BUS_BRIDGE_KEY`, `SWS_BUS_BRIDGE_INPUTS` | (empty = agriculture) | What the bridge reads, writes and asks SWS, see [sws-bus-bridge.md](components/sws-bus-bridge.md#settings) |
| `SEMBUS_ARTEFACTS_DIR` | `/artefacts` | `/artefacts` = mappings built into the bus image; `/site/artefacts` = your own from `CONFIG_DIR/semantic-bus/artefacts` |
| `LTA_SHARP_JAVA_MEM` | `8g` | Java heap for PRISM in the LTA-SHARP planner |
| `LOGISTICS_SCHEDULER_KAFKA_TOPIC`, `MANUFACTURING_SCHEDULER_KAFKA_TOPIC`, `HEALTHCARE_SCHEDULER_KAFKA_TOPIC` | (empty) | Kafka topic the scheduler takes requests from; empty = REST API only. Needs `semantic-bus`, see [the scheduler pages](components/logistics-scheduler.md#requests-through-kafka) |
| `BASE_DOMAIN` | `localhost` | Domain of the [gateway](gateway.md)'s addresses (`sws.localhost`, ...) |
| `GATEWAY_AUTH` | `off` | `on` asks everyone to sign in at the gateway; see [gateway-sign-in.md](gateway-sign-in.md) for it and the other `AUTH_*` and `KEYCLOAK_*` settings |
| `GATEWAY_PUBLIC_ROUTES` | (empty) | Built-in routes that stay open when sign-in is on, e.g. `lta-arch,sws` |
| `GATEWAY_BIND_ADDRESS` | `BIND_ADDRESS` | Address the gateway alone listens on: `0.0.0.0` opens only the gateway to your network |
| `WHATIF_PUBLIC_URL` | `http://localhost:8090` | Address people type in their browser to open the what-if tool |
| `OLLAMA_URL` | `http://host.docker.internal:11434` | Where your Ollama runs (the default is this machine) |

### Shared brokers

| Setting | Default | Meaning |
|---|---|---|
| `KAFKA_EXTERNAL_HOST` | `localhost` | Host name or IP your site's systems use to reach Kafka |
| `KAFKA_EXTERNAL_USER` | `ai4work` | Kafka login for your site's systems (SASL/PLAIN) |
| `RABBITMQ_USER` | `ai4work` | RabbitMQ login |

### Image versions

| Setting | Default |
|---|---|
| `SWS_TAG` | `1.2.0` |
| `SWS_ADAPTER_TAG` | `0.1.0` |
| `SEMBUS_TAG` | `1.1.0` |
| `SWS_BUS_BRIDGE_TAG` | `1.0.1` |
| `CONTEXT_AWARENESS_TAG` | `PENDING` |
| `LTA_SHARP_TAG` | `1.0` |
| `LTA_ARCH_TAG` | `PENDING` |
| `WHATIF_TAG` | `PENDING` |
| `LOGISTICS_SCHEDULER_TAG` | `1.0.0` |
| `MANUFACTURING_SCHEDULER_TAG` | `1.0.0` |
| `HEALTHCARE_SCHEDULER_TAG` | `1.0.0` |

`PENDING` means no image is published yet; see [versions.md](versions.md).

### Host ports

Change one only if the port is already used on your machine.

| Setting | Default | Service |
|---|---|---|
| `GATEWAY_PORT` | 8088 | The [gateway](gateway.md): every component at `<name>.<BASE_DOMAIN>` |
| `SWS_PORT` | 8080 | SWS |
| `SWS_ADAPTER_PORT` | 8081 | Adapter |
| `SWS_BUS_BRIDGE_PORT` | 8006 | Bus-to-SWS bridge |
| `SEMBUS_ADMIN_PORT` | 8082 | Semantic bus admin API |
| `LTA_SHARP_PORT` | 8001 | LTA-SHARP |
| `LTA_ARCH_PORT` | 8002 | ARCH planner |
| `LTA_ARCH_ADAPTATION_PORT` | 8007 | ARCH adaptation API |
| `WHATIF_PORT` | 8090 | What-if tool |
| `LOGISTICS_SCHEDULER_PORT` | 8003 | Logistics scheduler |
| `MANUFACTURING_SCHEDULER_PORT` | 8004 | Manufacturing scheduler |
| `HEALTHCARE_SCHEDULER_PORT` | 8005 | Healthcare scheduler |
| `KAFKA_EXTERNAL_PORT` | 9094 | Kafka for your site's systems |
| `RABBITMQ_PORT` | 5672 | RabbitMQ |
| `RABBITMQ_MGMT_PORT` | 15672 | RabbitMQ management web page |

### Secrets

| Setting | Needed by |
|---|---|
| `KAFKA_EXTERNAL_PASSWORD` | `semantic-bus`, only if your site's systems connect to Kafka. Empty = Kafka is reachable only inside the stack |
| `RABBITMQ_PASSWORD` | `context-awareness` |
| `CONTEXT_AWARENESS_TOKEN` | `context-awareness` (access token for the data source it monitors) |
| `POSTGRES_PASSWORD` | `what-if-tool` |
| `WHATIF_JWT_SECRET` | `what-if-tool` |
| `AUTH_CLIENT_SECRET` | `gateway-auth` and `keycloak` ([gateway sign-in](gateway-sign-in.md)) |
| `AUTH_COOKIE_SECRET` | `gateway-auth`; exactly 32 characters (`openssl rand -hex 16`) |
| `KEYCLOAK_ADMIN_PASSWORD` | `keycloak` |
| `KEYCLOAK_DB_PASSWORD` | `keycloak` |
