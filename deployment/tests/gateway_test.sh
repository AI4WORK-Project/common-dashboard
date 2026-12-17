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
  docker rm -f gw-test-fake-app gw-test-filler gw-test-fake-auth >/dev/null 2>&1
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
get_h() { # get_h <host> <path> <header>...: status code, body in $TMP/body
  local host="$1" path="$2"; shift 2
  local args=(); for h in "$@"; do args+=(-H "$h"); done
  curl -s -o "$TMP/body" -w '%{http_code}' -H "Host: $host" ${args[@]+"${args[@]}"} "http://127.0.0.1:$GATEWAY_PORT$path"
}
redirect_of() { # redirect_of <host> <header>: where the gateway sends that request
  curl -s -o /dev/null -w '%{http_code} %{redirect_url}' -H "Host: $1" -H "$2" "http://127.0.0.1:$GATEWAY_PORT/"
}
post_20mb() { # post_20mb <host> <path> <header>: status code of a 20 MB POST
  head -c 20000000 /dev/zero > "$TMP/upload.bin"
  curl -s -o /dev/null -w '%{http_code}' -X POST --data-binary @"$TMP/upload.bin" -H "Host: $1" -H "$3" "http://127.0.0.1:$GATEWAY_PORT$2"
}
refuses_to_start() { # refuses_to_start <log text>: the gateway stops and its log says why
  dc "" up -d gateway >/dev/null 2>&1; sleep 4
  local logs; logs="$(dc "" logs gateway 2>&1)"
  [[ "$logs" == *"$1"* ]] && [ "$(get localhost)" != 200 ]
}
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
    location ~ /cookies$ { return 200 "cookie=[$http_cookie]"; }
    location ~ /whoami$ { return 200 "user=[$http_x_forwarded_user] email=[$http_x_forwarded_email] groups=[$http_x_forwarded_groups]"; }
    location / { root /usr/share/nginx/html; }
}
EOF
  docker run -d --name gw-test-fake-app --network "$NET" --network-alias fake-app \
    -v "$TMP/fake.conf:/etc/nginx/conf.d/default.conf:ro" "$IMG" >/dev/null
}
fake_auth() { # a stand-in sign-in service: the cookie session=good is signed in as alice
  docker rm -f gw-test-fake-auth >/dev/null 2>&1
  cat > "$TMP/auth.conf" <<'EOF'
server {
    listen 80;
    location = /oauth2/auth {
        if ($http_cookie ~ "session=good") {
            add_header X-Auth-Request-User 3cbd93b4-uuid always;
            add_header X-Auth-Request-Preferred-Username alice always;
            add_header X-Auth-Request-Email alice@example.org always;
            add_header X-Auth-Request-Groups /team-a always;
            return 202;
        }
        return 401;
    }
    location /oauth2/start { return 200 "start"; }
}
EOF
  docker run -d --name gw-test-fake-auth --network "$NET" --network-alias fake-auth \
    -v "$TMP/auth.conf:/etc/nginx/conf.d/default.conf:ro" "$IMG" >/dev/null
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

c="$(get_h fake-app.localhost /whoami "X-Forwarded-User: admin" "X-Forwarded-Email: admin@example.org" "X-Forwarded-Groups: /admins")"
[ "$(body)" = "user=[] email=[] groups=[]" ] && ok "sign-in off: forged identity headers are removed" || fail "sign-in off: forged identity headers are removed" "$(body)"

c="$(get_h fake-app.localhost /cookies "Cookie: _oauth2_proxy=secret; a=1")"
[ "$(body)" = "cookie=[a=1]" ] && ok "sign-in off: the sign-in cookie never reaches components" || fail "sign-in off: the sign-in cookie never reaches components" "$(body)"
r="$(redirect_of "auth.localhost:$GATEWAY_PORT" "Accept: text/html")"
[ "$r" = "302 http://auth.localhost:$GATEWAY_PORT/realms/ai4work/account/" ] \
  && ok "the sign-in address opens Keycloak's account page" || fail "the sign-in address opens Keycloak's account page" "got $r"
c="$(get auth.localhost /admin/)"
[ "$c" = 404 ] && ok "Keycloak admin console is not routed" || fail "Keycloak admin console is not routed" "code=$c"
c="$(get auth.localhost /realms/master/protocol/openid-connect/token)"
[ "$c" = 404 ] && ok "Keycloak master realm is not routed" || fail "Keycloak master realm is not routed" "code=$c"
c="$(get auth.localhost /realms/ai4work/account)"
[ "$c" = 503 ] && ok "Keycloak sign-in pages are routed (not deployed here)" || fail "Keycloak sign-in pages are routed (not deployed here)" "code=$c"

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

# --- Run 4: sign-in on, with a stand-in sign-in service; rabbitmq kept public
routes; route fake-app.conf.template "Fake app" fake-app "http://fake-app:80"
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
cat > "$TMP/gateway/routes/public.conf.template" <<'EOF'
# title: Public app
server {
    listen 80;
    server_name public.${BASE_DOMAIN};
    set $upstream http://fake-app:80;
    include /etc/nginx/ai4work/proxy-public.conf;
}
EOF
export GATEWAY_AUTH=on OAUTH2_PROXY_UPSTREAM=fake-auth:80 GATEWAY_PUBLIC_ROUTES=rabbitmq
start && ok "sign-in on: gateway starts, landing page stays public" || fail "sign-in on: gateway starts, landing page stays public" "$(dc "" logs gateway 2>&1 | tail -3)"
fake_app; fake_auth
for _ in $(seq 1 15); do [ "$(get_h fake-app.localhost /whoami 'Cookie: session=good')" = 200 ] && break; sleep 1; done

r="$(redirect_of "fake-app.localhost:$GATEWAY_PORT" "Accept: text/html,application/xhtml+xml")"
[ "$r" = "302 http://fake-app.localhost:$GATEWAY_PORT/oauth2/start?rd=http://fake-app.localhost:$GATEWAY_PORT/" ] \
  && ok "sign-in on: a browser without a session is sent to sign-in" || fail "sign-in on: a browser without a session is sent to sign-in" "got $r"
c="$(get_h fake-app.localhost /whoami "Accept: application/json")"
[ "$c" = 401 ] && ok "sign-in on: a program without a token gets 401" || fail "sign-in on: a program without a token gets 401" "code=$c $(body | head -c 200)"
c="$(get_h fake-app.localhost /whoami "Cookie: session=good")"
[ "$c" = 200 ] && [ "$(body)" = "user=[alice] email=[] groups=[/team-a]" ] \
  && ok "sign-in on: the component sees who signed in" || fail "sign-in on: the component sees who signed in" "code=$c $(body | head -c 200)"
c="$(get_h fake-app.localhost /whoami "Cookie: session=good" "X-Forwarded-User: admin" "X-Forwarded-Groups: /admins")"
[ "$(body)" = "user=[alice] email=[] groups=[/team-a]" ] \
  && ok "sign-in on: forged identity headers are replaced" || fail "sign-in on: forged identity headers are replaced" "$(body)"
c="$(get_h fake-app.localhost /cookies "Cookie: a=1; _oauth2_proxy=secret; session=good; b=2")"
[ "$(body)" = "cookie=[a=1; session=good; b=2]" ] && ok "sign-in on: the sign-in cookie never reaches components" || fail "sign-in on: the sign-in cookie never reaches components" "code=$c $(body)"
c="$(get_h fake-app.localhost /cookies "Cookie: session=good; _oauth2_proxy=secret")"
[ "$(body)" = "cookie=[session=good]" ] && ok "sign-in on: the sign-in cookie is removed when last" || fail "sign-in on: the sign-in cookie is removed when last" "code=$c $(body)"
c="$(get_h fake-extra.localhost /upload/whoami "Accept: application/json")"
[ "$c" = 401 ] && ok "sign-in on: a route's own location is protected too" || fail "sign-in on: a route's own location is protected too" "code=$c"
c="$(get_h fake-extra.localhost /upload/whoami "Cookie: session=good")"
[ "$(body)" = "user=[alice] email=[] groups=[/team-a]" ] \
  && ok "sign-in on: a route's own location gets the user" || fail "sign-in on: a route's own location gets the user" "code=$c $(body | head -c 200)"
c="$(get_h public.localhost /whoami "X-Forwarded-User: admin")"
[ "$c" = 200 ] && [ "$(body)" = "user=[] email=[] groups=[]" ] \
  && ok "sign-in on: a proxy-public.conf route stays open, without identity" || fail "sign-in on: a proxy-public.conf route stays open, without identity" "code=$c $(body | head -c 200)"
c1="$(get_h rabbitmq.localhost / "Accept: application/json")"; c2="$(get_h sws.localhost / "Accept: application/json")"
[ "$c1" = 503 ] && [ "$c2" = 401 ] && ok "GATEWAY_PUBLIC_ROUTES keeps only the named built-in route open" \
  || fail "GATEWAY_PUBLIC_ROUTES keeps only the named built-in route open" "rabbitmq=$c1 sws=$c2"
c="$(get_h fake-app.localhost /oauth2/start)"
[ "$c" = 200 ] && [ "$(body)" = start ] && ok "sign-in on: /oauth2/ goes to the sign-in service" || fail "sign-in on: /oauth2/ goes to the sign-in service" "code=$c $(body | head -c 200)"
c="$(post_20mb fake-app.localhost /whoami "Cookie: session=good")"
[ "$c" = 200 ] && ok "sign-in on: 20 MB upload passes" || fail "sign-in on: 20 MB upload passes" "code=$c"

docker rm -f gw-test-fake-auth >/dev/null
c=""; for _ in $(seq 1 20); do c="$(get_h fake-app.localhost /whoami "Cookie: session=good")"; [ "$c" = 503 ] && break; sleep 1; done
[ "$c" = 503 ] && [[ "$(body)" == *"Sign-in is not available"* ]] \
  && ok "sign-in service down: fails closed" || fail "sign-in service down: fails closed" "code=$c $(body | head -c 200)"
c="$(get_h fake-app.localhost /oauth2/start)"
[ "$c" = 503 ] && [[ "$(body)" == *"Sign-in is not available"* ]] \
  && ok "sign-in service down: its own pages say so" || fail "sign-in service down: its own pages say so" "code=$c $(body | head -c 200)"
docker rm -f gw-test-fake-app >/dev/null 2>&1
dc "" down >/dev/null 2>&1

# --- Run 5: settings that would leave the gateway open by mistake stop it instead
routes
GATEWAY_PUBLIC_ROUTES=no-such-route refuses_to_start "no built-in route no-such-route" \
  && ok "unknown GATEWAY_PUBLIC_ROUTES name stops the gateway" || fail "unknown GATEWAY_PUBLIC_ROUTES name stops the gateway" "$(dc "" logs gateway 2>&1 | tail -2)"
dc "" down >/dev/null 2>&1
GATEWAY_AUTH=yes refuses_to_start "GATEWAY_AUTH must be on or off" \
  && ok "unknown GATEWAY_AUTH value stops the gateway" || fail "unknown GATEWAY_AUTH value stops the gateway" "$(dc "" logs gateway 2>&1 | tail -2)"
dc "" down >/dev/null 2>&1
unset GATEWAY_AUTH OAUTH2_PROXY_UPSTREAM GATEWAY_PUBLIC_ROUTES

finish
