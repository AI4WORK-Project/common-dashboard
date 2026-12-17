<!--
SPDX-FileCopyrightText: 2026 AI4Work Project contributors
SPDX-License-Identifier: MIT
-->

# Signing in at the gateway

Most components have no login of their own. With sign-in switched on, the
[gateway](gateway.md) lets nobody through to a component until they have signed in:

- **People** using a browser are sent to a Keycloak sign-in page. After signing in once,
  every component opens without asking again.
- **Programs** (your own systems calling a component's API) send a Keycloak access token:
  `Authorization: Bearer <token>`. A request with no token, an expired token or a token
  issued for something else gets `401`.

Sign-in is **off by default**, so nothing changes until you switch it on. When it's on,
it covers every route that goes through the gateway: the built-in components and your own
routes. The list page at `BASE_DOMAIN` stays open; it only shows links.

You can run the Keycloak that comes with this repository (the `keycloak` profile, or
`keycloak.enabled` on Kubernetes), or use a Keycloak your site already has.

## How it works

The gateway asks a small sign-in service, [oauth2-proxy](https://oauth2-proxy.github.io/oauth2-proxy/),
about every request. People sign in on Keycloak's pages at `auth.<BASE_DOMAIN>`. The
session is a cookie for `.<BASE_DOMAIN>`, so it covers every component's address.

- If the sign-in service isn't running while sign-in is on, people get a
  "Sign-in is not available" page. The gateway never lets them through to the component.
- Only Keycloak's sign-in pages are reachable at `auth.<BASE_DOMAIN>`. Its admin console
  and other realms are not. Opening `auth.<BASE_DOMAIN>` itself shows the person's
  Keycloak account page, where they can change their password.

**Sign-in needs a real domain name.** Browsers don't share one sign-in cookie between
`*.localhost` addresses, so `BASE_DOMAIN=localhost` (the default) doesn't work with
sign-in. For a test on one machine, use `BASE_DOMAIN=127.0.0.1.nip.io`: it's a public
DNS name that points every `*.127.0.0.1.nip.io` address at `127.0.0.1` (it needs internet
access for DNS). For a real deployment, use your own domain, with DNS for both
`<domain>` and `*.<domain>`.

## With Docker Compose

### 1. Settings

Generate the secrets once (`openssl rand -hex 24`; the cookie secret must be exactly 32
characters, so use `openssl rand -hex 16`), then in `.env`:

```dotenv
BASE_DOMAIN=127.0.0.1.nip.io
COMPOSE_PROFILES=sws,keycloak,gateway-auth
GATEWAY_AUTH=on
AUTH_CLIENT_SECRET=<openssl rand -hex 24>
AUTH_COOKIE_SECRET=<openssl rand -hex 16>
KEYCLOAK_ADMIN_PASSWORD=<openssl rand -hex 24>
KEYCLOAK_DB_PASSWORD=<openssl rand -hex 24>
AUTH_COOKIE_SECURE=false   # only for plain http:// on a test machine
```

`gateway-auth` is the sign-in service and `keycloak` is the bundled Keycloak. Leave out
`keycloak` if you use an [existing Keycloak](#existing-keycloak).

| Setting | Default | Meaning |
|---|---|---|
| `GATEWAY_AUTH` | `off` | `on` or `off`. Any other value stops the gateway with an error, so a typo never leaves components open |
| `GATEWAY_PUBLIC_ROUTES` | (empty) | Built-in routes that stay open, e.g. `lta-arch,sws`; see [keeping routes open](#keeping-routes-open) |
| `GATEWAY_BIND_ADDRESS` | `BIND_ADDRESS` | Address the gateway listens on. Set it to `0.0.0.0`, and keep `BIND_ADDRESS=127.0.0.1`, to open only the gateway to your network |
| `AUTH_CLIENT_SECRET` | (required) | Secret of the Keycloak client `ai4work-gateway` |
| `AUTH_COOKIE_SECRET` | (required) | 32 characters; encrypts the sign-in cookie |
| `AUTH_COOKIE_SECURE` | `true` | Send the cookie over HTTPS only. Set `false` only for plain `http://` tests, or sign-in loops |
| `AUTH_PUBLIC_URL` | `http://auth.<BASE_DOMAIN>:<GATEWAY_PORT>` | Where browsers reach the sign-in pages; with HTTPS, `https://auth.<your domain>` |
| `AUTH_ISSUER_URL` | `<AUTH_PUBLIC_URL>/realms/ai4work` | The Keycloak realm that issues tokens |
| `AUTH_BACKCHANNEL_URL` | `http://keycloak:8080/realms/ai4work` | How the sign-in service reaches that realm inside the stack |
| `AUTH_CLIENT_ID` | `ai4work-gateway` | The Keycloak client the gateway signs in with |
| `KEYCLOAK_ADMIN_PASSWORD` | (required with `keycloak`) | Password of Keycloak's `admin` user |
| `KEYCLOAK_DB_PASSWORD` | (required with `keycloak`) | Password of Keycloak's database |
| `KEYCLOAK_ADMIN_PORT` | `8089` | Port of Keycloak's admin console |
| `KEYCLOAK_ADMIN_BIND` | `127.0.0.1` | Address of the admin console. It doesn't follow `BIND_ADDRESS`, so opening the stack never opens the admin console |
| `KEYCLOAK_ADMIN_URL` | `http://localhost:<KEYCLOAK_ADMIN_PORT>` | Address you open the admin console at, if not that |

A missing secret stops the service that needs it, and its log says which one
(`docker compose logs gateway-auth`, `docker compose logs keycloak`); the sign-in
service uses its own names for them, listed in
[troubleshooting](troubleshooting.md#gateway-sign-in).

### 2. Start

```bash
docker compose up -d
```

Keycloak takes a minute or two to start the first time.

### 3. Create the first user

1. Open the admin console at http://localhost:8089 and sign in as `admin` with
   `KEYCLOAK_ADMIN_PASSWORD`. It is reachable from this machine only.
2. Pick the realm **ai4work** (top left), then **Users → Add user**. Fill in a user name
   (and an email, if you like), then **Create**.
3. On the user's **Credentials** tab, **Set password** and leave **Temporary** on: the
   person chooses their own password the first time they sign in.
4. Optionally, put people in groups (**Groups**). Components receive the groups, see
   [what components receive](#what-components-receive).

Now open a component, for example http://sws.127.0.0.1.nip.io:8088, and sign in.

### Opening it to other machines

Keep `BIND_ADDRESS=127.0.0.1` and set `GATEWAY_BIND_ADDRESS=0.0.0.0`. Your network then
reaches the gateway, which asks for sign-in, but not the components' own ports
(`SWS_PORT` and the others), which bypass it.

Use HTTPS on any network: put a TLS proxy in front of the gateway, set
`AUTH_PUBLIC_URL=https://auth.<your domain>`, and keep `AUTH_COOKIE_SECURE=true`.

**Keycloak reads the realm file only the first time it starts.** If you change
`AUTH_PUBLIC_URL` or `AUTH_CLIENT_SECRET` afterwards, change them in Keycloak too. In the
admin console, open realm **ai4work → Clients → ai4work-gateway**. Update **Valid
redirect URIs** to `<AUTH_PUBLIC_URL>/oauth2/callback`, and set the secret on the
**Credentials** tab.

## On Kubernetes

In your values file:

```yaml
gateway:
  baseDomain: ai4work.example.org
  ingress: {enabled: true, className: <your class>, tlsSecret: <TLS secret for the domain and *.domain>}
  auth:
    enabled: true
keycloak:
  enabled: true
  adminPassword: <openssl rand -hex 24>
  postgres:
    password: <openssl rand -hex 24>
secrets:
  authClientSecret: <openssl rand -hex 24>
  authCookieSecret: <openssl rand -hex 16>   # exactly 32 characters
```

Missing secrets stop the install with a message naming the value.

| Value | Default | Meaning |
|---|---|---|
| `gateway.auth.enabled` | `false` | Sign-in on or off |
| `gateway.auth.publicRoutes` | `[]` | Built-in routes that stay open, e.g. `[lta-arch, sws]` |
| `gateway.auth.publicUrl` | `http(s)://auth.<baseDomain>` | Where browsers reach the sign-in pages: `https` when the Ingress has a `tlsSecret` |
| `gateway.auth.issuerUrl` | `<publicUrl>/realms/ai4work` | The Keycloak realm that issues tokens |
| `gateway.auth.backchannelUrl` | the bundled Keycloak's Service, else `issuerUrl` | How the sign-in service reaches that realm inside the cluster |
| `gateway.auth.clientId` | `ai4work-gateway` | The Keycloak client the gateway signs in with |
| `gateway.auth.cookieSecure` | `true` | `false` only for plain `http://` tests |
| `secrets.authClientSecret` | (required) | Secret of that client |
| `secrets.authCookieSecret` | (required) | 32 characters; encrypts the sign-in cookie |
| `keycloak.enabled` | `false` | The bundled Keycloak, at `auth.<baseDomain>` |
| `keycloak.adminPassword` | (required) | Password of Keycloak's `admin` user |
| `keycloak.postgres.password` | (required) | Password of Keycloak's database |
| `keycloak.adminUrl` | `http://localhost:8080` | Where you open the admin console through `port-forward` |

The admin console is not published. Open it through `kubectl port-forward`, then go to
http://localhost:8080/admin and follow [create the first user](#3-create-the-first-user):

```bash
kubectl -n ai4work port-forward svc/ai4work-keycloak 8080:8080
```

If port 8080 is taken on your machine, forward another one (`18080:8080`) and set
`keycloak.adminUrl: http://localhost:18080`.

Anything running inside the cluster can reach Keycloak's Service, including its admin
login. If your cluster enforces NetworkPolicies, allow traffic to `ai4work-keycloak`
only from the gateway's sign-in service (`app.kubernetes.io/name: gateway-auth`) and the
gateway.

To try it on a test cluster without a domain, use
`gateway.baseDomain: <name>.127.0.0.1.nip.io` with an Ingress controller on port 80, and
`gateway.auth.cookieSecure: false`.

The note under [opening it to other machines](#opening-it-to-other-machines) applies
here too: Keycloak reads its realm only on first install.

## Existing Keycloak

Use a Keycloak your site already runs instead of the bundled one.

1. In your realm, create a client for the gateway:
   - **Client authentication** on (confidential), **Standard flow** on, other flows off;
   - **Valid redirect URIs**: `https://auth.<your domain>/oauth2/callback` (the gateway
     serves the callback at that address);
   - under **Advanced**, PKCE method `S256`;
   - in its dedicated client scope, add two mappers: an **Audience** mapper
     (`oidc-audience-mapper`) that adds the client's own ID to access tokens, and a
     **Group Membership** mapper with claim name `groups` and full group path on.
2. Point the gateway at it:
   - Compose: don't add the `keycloak` profile. Set `AUTH_ISSUER_URL` to
     `https://<keycloak>/realms/<realm>`, `AUTH_CLIENT_ID`, and `AUTH_CLIENT_SECRET`.
     Set `AUTH_BACKCHANNEL_URL` to the same address as the issuer (or to one the stack
     can reach), and `AUTH_PUBLIC_URL=https://auth.<your domain>`.
   - Kubernetes: `keycloak.enabled: false`, and set `gateway.auth.issuerUrl`,
     `gateway.auth.clientId` and `secrets.authClientSecret`.

## Programs

A program gets its own Keycloak client and swaps that client's secret for short-lived
access tokens.

1. In the admin console, realm **ai4work → Clients → Create client**. Give it a client
   ID, for example `my-system`. Turn **Client authentication** and **Service accounts
   roles** on, and **Standard flow** off.
2. Its tokens must name the gateway as their audience. On the client's **Client scopes**
   tab, open `my-system-dedicated` and choose **Add mapper → By configuration →
   Audience**. Set **Included Client Audience** to `ai4work-gateway`, with **Add to
   access token** on. Without this mapper (`oidc-audience-mapper`), the gateway refuses
   the program's tokens with `401`.
3. Copy the secret from the **Credentials** tab.
4. Get a token and call a component:

```bash
TOKEN="$(curl -s -d grant_type=client_credentials -d client_id=my-system -d client_secret="$MY_SYSTEM_SECRET" \
  https://auth.ai4work.example.org/realms/ai4work/protocol/openid-connect/token \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["access_token"])')"
curl -H "Authorization: Bearer $TOKEN" https://sws.ai4work.example.org/
```

A token lasts one hour (the bundled realm's setting). Reuse it until then; when a call
gets `401`, fetch a new one. To change how long tokens last, in the admin console: for
every program, realm **ai4work → Realm settings → Tokens → Access Token Lifespan**; for
one program, its client's **Advanced** tab, **Access Token Lifespan**. A longer lifetime
means a leaked token, or a program you disable, keeps working longer.

## What components receive

| Header | Value |
|---|---|
| `X-Forwarded-User` | The person's Keycloak user name; for a program, `service-account-<client ID>` |
| `X-Forwarded-Groups` | Their groups as full paths (`/team-a`), followed by their Keycloak roles as `role:<name>` |

The gateway sets these headers itself and removes any copy a client sends, whether
sign-in is on or off. It sends no email: people can change their own email in Keycloak,
and an unchecked email could be passed off as someone else's.

Components never receive the sign-in cookie (`_oauth2_proxy`): the gateway removes it, so
a component can't reuse someone's session on the others.

Trust these headers only on requests that came through the gateway. A component's own
port (`SWS_PORT` and the others) doesn't go through it, so keep those ports on this
machine (`BIND_ADDRESS=127.0.0.1`).

## Keeping routes open

- **Built-in routes:** list them in `GATEWAY_PUBLIC_ROUTES` (Compose) or
  `gateway.auth.publicRoutes` (Kubernetes). The names are the route files':
  `context-awareness`, `keycloak`, `lta-arch`, `lta-sharp`, `rabbitmq`,
  `semantic-bus`, `sws`, `sws-adapter`, `what-if`. An unknown name stops the gateway with
  an error.
- **Your own routes:** include `proxy-public.conf` instead of `proxy.conf`:

  ```nginx
  include /etc/nginx/ai4work/proxy-public.conf;
  ```

An open route gets no identity headers.

## Signing out

Give people this link (on any component's address). It ends the gateway's session first,
then Keycloak's:

```text
https://sws.ai4work.example.org/oauth2/sign_out?rd=https%3A%2F%2Fauth.ai4work.example.org%2Frealms%2Fai4work%2Fprotocol%2Fopenid-connect%2Flogout%3Fclient_id%3Dai4work-gateway
```

The `rd=` part is the address of Keycloak's sign-out page, URL-encoded. Plain
`/oauth2/sign_out` ends only the gateway's session, and Keycloak then signs the person
straight back in.

## Limits

- A session lasts one hour. After that the browser goes back through Keycloak, which
  signs the person in again without asking while their Keycloak session is alive. So a
  user you disable or sign out in Keycloak keeps access for up to an hour. Likewise, a
  program's token keeps working until it expires (one hour), even if you disable the
  program's client.

- Everyone who signs in can open every protected component. Limiting a component to a
  group is not available yet.
- A link with several query parameters (`?a=1&b=2`) keeps only the first one after
  signing in.
