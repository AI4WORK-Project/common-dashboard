<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# The gateway: one address per component

The gateway is a single entry point for every web-facing component. Each component gets
its own address, `<name>.<BASE_DOMAIN>`, and `BASE_DOMAIN` itself shows a page listing
them all. The gateway works the same way with Docker Compose and on Kubernetes: same
addresses, same pages, same route files.

A component you didn't deploy, or that isn't running, shows a "not deployed" page. The
gateway itself keeps running.

Most components have no login of their own. The gateway can ask everyone to sign in
first, with Keycloak: people in a browser, and programs with a token. It's off by default;
see [gateway-sign-in.md](gateway-sign-in.md).

## What you get

With the defaults (`BASE_DOMAIN=localhost`, `GATEWAY_PORT=8088`):

| Address | Component | What is there |
|---|---|---|
| http://localhost:8088 | — | The list of all components |
| http://sws.localhost:8088 | Sliding work sharing | REST API |
| http://sws-adapter.localhost:8088 | Pilot-to-SWS adapter | REST API |
| http://sws-bus-bridge.localhost:8088 | Bus-to-SWS bridge | `/health` |
| http://semantic-bus.localhost:8088 | Semantic message bus | Admin API (`/healthz`, `/readyz`, `/artefacts`) |
| http://context-awareness.localhost:8088 | Context awareness | REST API |
| http://lta-sharp.localhost:8088 | LTA-SHARP planner | Web page and API (`/docs`) |
| http://lta-arch.localhost:8088 | ARCH planner | Web page and API (`/docs`) |
| http://lta-arch-adaptation.localhost:8088 | ARCH adaptation | API (`/docs`) |
| http://what-if.localhost:8088 | What-if tool | Web app |
| http://logistics-scheduler.localhost:8088 | Logistics scheduler | REST API (`/docs`, `/last_schedule_gantt`) |
| http://manufacturing-scheduler.localhost:8088 | Manufacturing scheduler | REST API (`/docs`, `/last_schedule_gantt`) |
| http://healthcare-scheduler.localhost:8088 | Healthcare scheduler | REST API (`/docs`, `/last_schedule_gantt`) |
| http://rabbitmq.localhost:8088 | RabbitMQ | Management web page |

Browsers and `curl` treat every `*.localhost` name as this machine, so locally this
needs no setup.

Kafka and RabbitMQ's message port (5672) are not web traffic. They keep their own
ports. The components also keep their own ports (`SWS_PORT` and the others), so systems
that already call them directly keep working.

## Using it with Docker Compose

The gateway always starts, whatever `COMPOSE_PROFILES` lists. In `.env`:

| Setting | Default | Meaning |
|---|---|---|
| `GATEWAY_PORT` | 8088 | Port of the gateway on this machine |
| `BASE_DOMAIN` | `localhost` | Components are at `<name>.<BASE_DOMAIN>` |

Like every port, the gateway listens on this machine only, unless you change
`BIND_ADDRESS` (read [Opening the stack to other machines](troubleshooting.md#opening-the-stack-to-other-machines) first).
To serve it under your own domain, for example `ai4work.example.org`, set
`BASE_DOMAIN=ai4work.example.org`, and point two DNS names at this machine:
`ai4work.example.org` and `*.ai4work.example.org`.

If you use the what-if tool through the gateway, set
`WHATIF_PUBLIC_URL=http://what-if.localhost:8088` (or your own address), so the links
it creates point there.

## Using it on Kubernetes

The chart deploys the gateway by default (`gateway.enabled: true`). For the same
addresses as with Compose, forward its port:

```bash
kubectl -n ai4work port-forward svc/ai4work-gateway 8088:80
```

Then open http://localhost:8088 and http://sws.localhost:8088, as above.

To serve it under your own domain, add this to your values file:

```yaml
gateway:
  baseDomain: ai4work.example.org
  ingress:
    enabled: true
    className: nginx          # your cluster's Ingress class
    tlsSecret: ai4work-tls    # optional: a certificate for ai4work.example.org and *.ai4work.example.org
```

Then point two DNS names at your cluster's Ingress: `ai4work.example.org` and
`*.ai4work.example.org`. The gateway's own routes do the rest; you don't need an Ingress
per component.

**This publishes every component at once.** Most components, the semantic bus admin API
and the RabbitMQ management page have no login of their own. Enable the Ingress only on
a network you trust, or behind your own authentication and TLS.

The Ingress must allow what the gateway allows: uploads up to 50 MB and requests of up
to 20 minutes. The chart sets this for ingress-nginx
(`nginx.ingress.kubernetes.io/proxy-body-size: 50m`, `proxy-read-timeout` and
`proxy-send-timeout` `"1200"`). For another Ingress controller, set its equivalents in
`gateway.ingress.annotations`.

## Adding your own component

You can put your own web-facing services behind the gateway, next to the AI4Work
components. Each one needs a **route file**.

### The route file

```nginx
# title: My planner
server {
    listen 80;
    server_name my-planner.${BASE_DOMAIN};
    set $upstream http://my-planner:8000;
    include /etc/nginx/ai4work/proxy.conf;
}
```

Line by line:

- `# title:` is the name shown on the gateway's list page.
- `server_name` is the address: `my-planner.${BASE_DOMAIN}` becomes
  `my-planner.localhost`, or `my-planner.ai4work.example.org`. Pick a prefix no other
  route uses.
- `set $upstream` is where your service answers: scheme, name and port, no path
  (`http://my-planner:8000`, not `http://my-planner:8000/app`). This is the only line
  that differs between Compose and Kubernetes (see below).
- `include /etc/nginx/ai4work/proxy.conf;` adds what every route needs: forwarded
  headers, uploads up to 50 MB, requests of up to 20 minutes, WebSockets, and the
  "not deployed" page when your service is down. When [sign-in](gateway-sign-in.md) is
  on, it also asks for sign-in. To keep your route open, include
  `/etc/nginx/ai4work/proxy-public.conf` instead.

Name the file `<name>.conf.template`, for example `my-planner.conf.template`. Never put
passwords or tokens in a route file.

### With Docker Compose

1. Put the file in `$CONFIG_DIR/gateway/routes/`, for example
   `config/gateway/routes/my-planner.conf.template`.
2. Your service must be on the stack's network, `ai4work_default`. If you run it with
   its own Compose file, add:

   ```yaml
   services:
     my-planner:
       image: <your image>
   networks:
     default:
       name: ai4work_default
       external: true
   ```

   The address in `set $upstream` is `http://<service name>:<port inside the container>`,
   here `http://my-planner:8000`.
3. Apply it: `docker compose restart gateway`.

### On Kubernetes

1. Use the same file, with `set $upstream` pointing at your Service's full name:
   `http://<service>.<namespace>.svc.cluster.local:<port>`, for example
   `http://my-planner.my-namespace.svc.cluster.local:8000`. Use the full name: the
   gateway does not complete short names (`my-planner`) the way pods usually do.
2. Put your route files in a ConfigMap:

   ```bash
   kubectl -n ai4work create configmap ai4work-site-routes --from-file=config/gateway/routes/
   ```

3. Tell the chart about it, in your values file:

   ```yaml
   gateway:
     siteRoutesConfigMap: ai4work-site-routes
   ```

   and run `helm upgrade` as usual. The files are mounted at
   `/etc/nginx/templates/site-routes`, where Compose mounts them too.
4. To change your routes later, update the ConfigMap and restart the gateway:

   ```bash
   kubectl -n ai4work create configmap ai4work-site-routes --from-file=config/gateway/routes/ --dry-run=client -o yaml | kubectl -n ai4work apply -f -
   kubectl -n ai4work rollout restart deploy/ai4work-gateway
   ```

If your cluster enforces NetworkPolicies, allow traffic from the gateway's pods
(`app.kubernetes.io/name: gateway`) to your service.

### Special cases

You can add `location` blocks above the `include` line for one path that needs
different settings. They get the same forwarded headers and timeouts as the rest of the
route. Don't add a `location /`: the include line already has one, and nginx refuses a
duplicate. For example, to accept uploads up to 500 MB on `/upload`:

```nginx
    location /upload {
        client_max_body_size 500m;
        proxy_pass $upstream;
    }
```

If such a location sets its own `proxy_set_header`, nginx drops the route's headers for
that location, including the ones that say who signed in. Repeat these four lines in it,
or a client could send its own identity headers, and your service would receive the
sign-in cookie:

```nginx
        proxy_set_header X-Forwarded-User $ai4work_user;
        proxy_set_header X-Forwarded-Groups $ai4work_groups;
        proxy_set_header X-Forwarded-Email "";
        proxy_set_header Cookie $ai4work_cookie;
```

The same goes for `error_page`: a location with its own loses the sign-in redirect, and
browsers get a bare `401` instead of the sign-in page.

## Checking the configuration

To see the configuration the gateway actually loaded, with your routes filled in:

```bash
docker compose exec gateway nginx -T
kubectl -n ai4work exec deploy/ai4work-gateway -- nginx -T
```

If a route file has a mistake, the gateway does not start, and its log names the file
and line: `docker compose logs gateway`, or `kubectl -n ai4work logs deploy/ai4work-gateway`.
More in [troubleshooting](troubleshooting.md#gateway-not-deployed-page-or-the-gateway-does-not-start).
