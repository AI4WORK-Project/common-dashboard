#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# End-to-end test of gateway sign-in on real containers: the bundled Keycloak, the sign-in
# service, the gateway and a stand-in component. The checks are in auth_flow.py.
# Needs Docker and Python 3.
source "$(dirname "$0")/lib.sh"
export COMPOSE_PROJECT_NAME=auth-test GATEWAY_PORT=18089 KEYCLOAK_ADMIN_PORT=18189
export BASE_DOMAIN=127.0.0.1.nip.io GATEWAY_AUTH=on AUTH_COOKIE_SECURE=false   # plain HTTP here
AUTH_CLIENT_SECRET="$(openssl rand -hex 24)"; AUTH_COOKIE_SECRET="$(openssl rand -hex 16)"
KEYCLOAK_ADMIN_PASSWORD="$(openssl rand -hex 16)"; KEYCLOAK_DB_PASSWORD="$(openssl rand -hex 16)"
export AUTH_CLIENT_SECRET AUTH_COOKIE_SECRET KEYCLOAK_ADMIN_PASSWORD KEYCLOAK_DB_PASSWORD
P="keycloak,gateway-auth"
TMP="$(mktemp -d)"; export CONFIG_DIR="$TMP"
cleanup() {
  dc "$P" down -v >/dev/null 2>&1
  docker rm -f auth-test-fake-app >/dev/null 2>&1
  rm -rf "$TMP"
}
trap cleanup EXIT

# two site routes to one stand-in component, which echoes who the gateway says signed in
mkdir -p "$TMP/gateway/routes"
for n in app app2; do
  printf '# title: %s\nserver {\n    listen 80;\n    server_name %s.${BASE_DOMAIN};\n    set $upstream http://fake-app:80;\n    include /etc/nginx/ai4work/proxy.conf;\n}\n' "$n" "$n" \
    > "$TMP/gateway/routes/$n.conf.template"
done
cat > "$TMP/fake.conf" <<'CONF'
server {
    listen 80;
    location / { return 200 "user=[$http_x_forwarded_user] email=[$http_x_forwarded_email] groups=[$http_x_forwarded_groups]"; }
}
CONF

dc "$P" up -d >/dev/null 2>&1 && ok "stack starts (keycloak, gateway-auth, gateway)" || fail "stack starts" "$(dc "$P" logs 2>&1 | tail -5)"
docker run -d --name auth-test-fake-app --network auth-test_default --network-alias fake-app \
  -v "$TMP/fake.conf:/etc/nginx/conf.d/default.conf:ro" nginx:1.29.3-alpine >/dev/null

c=""; for _ in $(seq 1 120); do
  c="$(curl -s -o /dev/null -w '%{http_code}' -H "Host: auth.$BASE_DOMAIN:$GATEWAY_PORT" "http://127.0.0.1:$GATEWAY_PORT/realms/ai4work/.well-known/openid-configuration")"
  [ "$c" = 200 ] && break; sleep 2
done
[ "$c" = 200 ] && ok "Keycloak serves realm ai4work through the gateway" \
  || fail "Keycloak serves realm ai4work through the gateway" "code=$c $(dc "$P" logs keycloak 2>&1 | tail -5)"

if python3 -I "$ROOT/tests/auth_flow.py"; then ok "sign-in flows (auth_flow.py)"; else fail "sign-in flows (auth_flow.py)" "$(dc "$P" logs gateway-auth 2>&1 | tail -8)"; fi
finish
