#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Runtime test of the gateway: starts it alone (no components), with a stand-in site
# component, and checks routing, the landing and not-deployed pages, and route-file errors.
# Needs Docker.
source "$(dirname "$0")/lib.sh"
export COMPOSE_PROJECT_NAME=gw-test GATEWAY_PORT=18088
TMP="$(mktemp -d)"; export CONFIG_DIR="$TMP"
NET=gw-test_default
IMG=nginx:1.29.3-alpine
cleanup() {
  dc "" down -v >/dev/null 2>&1
  docker rm -f gw-test-fake-app gw-test-filler >/dev/null 2>&1
  rm -rf "$TMP"
}
trap cleanup EXIT

routes() { rm -rf "$TMP/gateway"; mkdir -p "$TMP/gateway/routes"; }
route() { # route <file> <title> <host prefix> <upstream>
  cat > "$TMP/gateway/routes/$1" <<EOF
# title: $2
server {
    listen 80;
    server_name $3.\${BASE_DOMAIN};
    set \$upstream $4;
    include /etc/nginx/ai4work/proxy.conf;
}
EOF
}
get() { curl -s -o "$TMP/body" -w '%{http_code}' -H "Host: $1" "http://127.0.0.1:$GATEWAY_PORT${2:-/}"; }
body() { cat "$TMP/body"; }
start() { # start the gateway; true once it answers
  dc "" up -d gateway >/dev/null 2>&1
  for _ in $(seq 1 30); do [ "$(get localhost)" = 200 ] && return 0; sleep 1; done
  return 1
}
fake_app() { # a stand-in component that echoes what the gateway sends it
  docker rm -f gw-test-fake-app >/dev/null 2>&1
  cat > "$TMP/fake.conf" <<'EOF'
server {
    listen 80;
    client_max_body_size 100m;  # stock nginx refuses over 1 MB itself; the upload test must check the gateway
    location ~ /headers$ { return 200 "host=$http_host xfh=$http_x_forwarded_host proto=$http_x_forwarded_proto"; }
    location = /redir { return 301 /target; }
    location / { root /usr/share/nginx/html; }
}
EOF
  docker run -d --name gw-test-fake-app --network "$NET" --network-alias fake-app \
    -v "$TMP/fake.conf:/etc/nginx/conf.d/default.conf:ro" "$IMG" >/dev/null
}
ip_of() { docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$1"; }

# --- Run 1: a working site route next to the built-in ones (no component deployed)
routes; route fake-app.conf.template "Fake app" fake-app "http://fake-app:80"
# a site route with its own location, as docs/gateway.md shows under "Special cases"
cat > "$TMP/gateway/routes/fake-extra.conf.template" <<'EOF'
# title: Fake app with an extra location
server {
    listen 80;
    server_name fake-extra.${BASE_DOMAIN};
    set $upstream http://fake-app:80;
    location /upload { client_max_body_size 500m; proxy_pass $upstream; }
    include /etc/nginx/ai4work/proxy.conf;
}
EOF
start && ok "gateway starts with no component deployed" || fail "gateway starts with no component deployed" "$(dc "" logs gateway 2>&1 | tail -3)"
fake_app

c="$(get localhost)"
[ "$c" = 200 ] && [[ "$(body)" == *"Sliding work sharing"* ]] && [[ "$(body)" == *"Fake app"* ]] \
  && ok "landing page lists the routes" || fail "landing page lists the routes" "code=$c $(body | head -c 300)"
c="$(get nope.localhost)"
[ "$c" = 200 ] && [[ "$(body)" == *"Fake app"* ]] && ok "unknown address shows the landing page" || fail "unknown address shows the landing page" "code=$c"

c=""; for _ in $(seq 1 15); do c="$(get fake-app.localhost)"; [ "$c" = 200 ] && break; sleep 1; done
[ "$c" = 200 ] && [[ "$(body)" == *"Welcome to nginx"* ]] && ok "site route reaches its component" || fail "site route reaches its component" "code=$c $(body | head -c 200)"

c="$(get fake-app.localhost:$GATEWAY_PORT /headers)"
[[ "$(body)" == "host=fake-app.localhost:$GATEWAY_PORT xfh=fake-app.localhost:$GATEWAY_PORT proto=http" ]] \
  && ok "component sees the address with its port" || fail "component sees the address with its port" "$(body)"
loc="$(curl -s -o /dev/null -w '%{redirect_url}' -H "Host: fake-app.localhost:$GATEWAY_PORT" "http://127.0.0.1:$GATEWAY_PORT/redir")"
[ "$loc" = "http://fake-app.localhost:$GATEWAY_PORT/target" ] && ok "redirects keep the gateway's port" || fail "redirects keep the gateway's port" "got $loc"
c="$(curl -s -o "$TMP/body" -w '%{http_code}' -H "Host: fake-app.localhost:$GATEWAY_PORT" -H 'X-Forwarded-Proto: https' "http://127.0.0.1:$GATEWAY_PORT/headers")"
[[ "$(body)" == *"proto=https"* ]] && ok "scheme from an Ingress in front is kept" || fail "scheme from an Ingress in front is kept" "$(body)"
c="$(get fake-extra.localhost:$GATEWAY_PORT /upload/headers)"
[[ "$(body)" == "host=fake-extra.localhost:$GATEWAY_PORT xfh=fake-extra.localhost:$GATEWAY_PORT proto=http" ]] \
  && ok "a route's own location keeps the proxy settings" || fail "a route's own location keeps the proxy settings" "$(body)"

c="$(get sws.localhost)"
[ "$c" = 503 ] && [[ "$(body)" == *"is not deployed or not running"* ]] \
  && ok "missing component shows the not-deployed page" || fail "missing component shows the not-deployed page" "code=$c $(body | head -c 200)"

[ "$(docker inspect -f '{{.State.Status}}' gw-test-gateway-1 2>/dev/null)" = running ] \
  && ok "gateway stays up with every built-in component missing" || fail "gateway stays up with every built-in component missing"

head -c 20000000 /dev/zero > "$TMP/upload.bin"
c="$(curl -s -o /dev/null -w '%{http_code}' -X POST --data-binary @"$TMP/upload.bin" -H 'Host: fake-app.localhost' "http://127.0.0.1:$GATEWAY_PORT/")"
[ "$c" != 413 ] && [ "$c" != 000 ] && ok "20 MB upload passes (got $c)" || fail "20 MB upload passes" "code=$c"

ip1="$(ip_of gw-test-fake-app)"
docker rm -f gw-test-fake-app >/dev/null
docker run -d --name gw-test-filler --network "$NET" "$IMG" >/dev/null  # takes the freed address
fake_app; ip2="$(ip_of gw-test-fake-app)"
c=""; for _ in $(seq 1 15); do c="$(get fake-app.localhost)"; [ "$c" = 200 ] && break; sleep 1; done
[ -n "$ip1" ] && [ "$ip1" != "$ip2" ] && [ "$c" = 200 ] \
  && ok "route follows a recreated container ($ip1 -> $ip2)" || fail "route follows a recreated container" "ip $ip1 -> $ip2, code=$c"
docker rm -f gw-test-fake-app gw-test-filler >/dev/null 2>&1
dc "" down >/dev/null 2>&1

# --- Run 2: a broken route file stops the gateway, and the log names it
routes; printf 'server {\n' > "$TMP/gateway/routes/bad.conf.template"
dc "" up -d gateway >/dev/null 2>&1; sleep 4
logs="$(dc "" logs gateway 2>&1)"
[[ "$logs" == *"bad.conf"* ]] && ok "bad route file is named in the log" || fail "bad route file is named in the log" "$(echo "$logs" | tail -3)"
dc "" down >/dev/null 2>&1

# --- Run 3: a site route that reuses a built-in address
routes; route dup.conf.template "Duplicate" sws "http://fake-app:80"
start; fake_app
logs="$(dc "" logs gateway 2>&1)"
[[ "$logs" == *"conflicting server name"* ]] && ok "duplicate address is reported" || fail "duplicate address is reported" "$(echo "$logs" | tail -3)"
c="$(get sws.localhost)"
[ "$c" = 503 ] && ok "built-in route wins over a duplicate" || fail "built-in route wins over a duplicate" "code=$c"

finish
