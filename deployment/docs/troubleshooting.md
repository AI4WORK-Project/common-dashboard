<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Troubleshooting

Start with the state and the logs:

```bash
docker compose ps -a
```

```bash
docker compose logs <service>
```

## A component stops right after starting

Its log names the missing setting or file, for example
`sws-adapter: SWS_ADAPTER_PROFILE must be set in .env` or
`sws: ./config/sws/application-x.yml not found`. Fill it in (`.env` or your
`CONFIG_DIR`), then run `docker compose up -d` again.

## "port is already allocated" / "address already in use"

Another program uses that port. Change the matching `*_PORT` setting in `.env` (see
[choosing-components.md](choosing-components.md#host-ports)).

## `kafka-topics` exited with an error

- `kafka-topics.txt is not readable inside the container`: on Linux, containers run as
  their own user and can only read files that others may read. Run
  `chmod -R a+rX <your CONFIG_DIR>`. The same applies to every file in `CONFIG_DIR`.

- `kafka-topics.txt not found or empty`: create `CONFIG_DIR/kafka-topics.txt`
  ([format](pilot-configuration.md#semantic-bus-semantic-bus-kafka-topicstxt)).
- The semantic bus then waits; it starts once the topics job succeeds
  (`docker compose up -d` again).

## Kafka: "Authentication failed"

Your system uses the wrong login. It must use `KAFKA_EXTERNAL_USER` /
`KAFKA_EXTERNAL_PASSWORD` with SASL/PLAIN on `KAFKA_EXTERNAL_HOST:KAFKA_EXTERNAL_PORT`
([example](components/semantic-bus.md#connecting-your-sites-systems-to-kafka)).
If you changed the password, restart Kafka: `docker compose up -d kafka`.

## Kafka: clients connect, then fail with "localhost" errors

`KAFKA_EXTERNAL_HOST` must be the name or IP the client machine uses to reach this
machine, not `localhost`, when the client runs elsewhere.

## LTA-SHARP is killed or very slow

- Out of memory: give Docker more memory than `LTA_SHARP_JAVA_MEM` (Docker Desktop →
  Settings → Resources), or lower `LTA_SHARP_JAVA_MEM` for small scenarios.
- On Apple Silicon the amd64 image runs emulated and is much slower.

## SWS or the adapter start slowly on a Mac with Apple Silicon

Their images are amd64-only and run emulated. This is expected.

## What-if tool: AI features do not answer

- Is Ollama running and reachable at `OLLAMA_URL`? On Linux with Ollama on the same
  machine, Ollama must listen on an address containers can reach (`OLLAMA_HOST=0.0.0.0`).
- Calls other than `generate`, `chat` and `tags` are refused on purpose (403).

## "unauthorized" or "denied" when pulling images

See [images-and-access.md](images-and-access.md).

## Opening the stack to other machines

By default every port listens on this machine only (`BIND_ADDRESS=127.0.0.1`).
Setting `BIND_ADDRESS=0.0.0.0` makes **all** published ports reachable from your
network. Before you do:

- Most components (SWS, adapter, planners, bus admin API) have **no login**.
- Kafka asks for a login but the connection is **not encrypted**; so is RabbitMQ.
- Do it only on a trusted network or VPN, or keep `BIND_ADDRESS=127.0.0.1` and put a
  reverse proxy with TLS and authentication on this machine in front of the web apps.
- Check your firewall: Docker's published ports can bypass host firewall rules on Linux.

## Gateway: "not deployed" page, or the gateway does not start

- **"not deployed or not running" page**: the component at that address is not selected
  (`COMPOSE_PROFILES`, or `<component>.enabled` on Kubernetes) or has not started. Check
  `docker compose ps` and the component's logs. For your own route, check the address in
  `set $upstream`: on Kubernetes it must be the full `<service>.<namespace>.svc.cluster.local` name.
- **The gateway does not start**: a route file has a mistake. The log names the file and
  line: `docker compose logs gateway`. Fix or remove the file, then `docker compose restart gateway`.
- **"conflicting server name" in the log**: two route files use the same address. The
  first one loaded (the built-in one) is used; give your route another prefix.
- **The gateway stops with "GATEWAY_AUTH must be on or off"** or **"GATEWAY_PUBLIC_ROUTES:
  no built-in route ..."**: fix that setting in `.env`. The gateway refuses to start rather
  than leave components open by mistake.
- **`*.localhost` addresses don't open**: some older tools don't treat `*.localhost` as
  this machine. Use a current browser, or `curl -H 'Host: sws.localhost' http://localhost:8088/`.

## Gateway sign-in

See [gateway-sign-in.md](gateway-sign-in.md) for the setup.

- **"Sign-in is not available" page**: sign-in is on (`GATEWAY_AUTH=on`) but the sign-in
  service isn't running. Add `gateway-auth` to `COMPOSE_PROFILES`, then check
  `docker compose logs gateway-auth`:
  - "missing setting: client-secret": set `AUTH_CLIENT_SECRET`;
  - "missing setting: cookie-secret": set `AUTH_COOKIE_SECRET`;
  - "cookie_secret must be 16, 24, or 32 bytes": `AUTH_COOKIE_SECRET` must be exactly 32
    characters (`openssl rand -hex 16`).
- **After signing in you land on the sign-in page again, or see "403 Forbidden" from
  OAuth2 Proxy**: the sign-in cookie was not kept. Either you use plain `http://` with
  `AUTH_COOKIE_SECURE=true` (set it to `false` for a plain-HTTP test), or `BASE_DOMAIN` is
  `localhost` (use a real domain, or `127.0.0.1.nip.io` for a test).
- **Keycloak says "Invalid parameter: redirect_uri"**: `AUTH_PUBLIC_URL` changed after
  Keycloak's first start. Update **Valid redirect URIs** of the client `ai4work-gateway`
  in the admin console.
- **Keycloak says "HTTPS required"**: you opened it over plain HTTP from another network.
  Put TLS in front of the gateway.
- **A program gets 401 with a token**: the token has no `ai4work-gateway` audience (add
  the Audience mapper to the program's client), or it expired (tokens last 5 minutes).
