#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
source "$(dirname "$0")/lib.sh"

# Nothing selected -> only the gateway (the entry point) runs
assert_services "" "gateway"

# Task 2: shared brokers start only with the components that need them
assert_has_services "semantic-bus" "kafka kafka-topics"
assert_has_services "context-awareness" "rabbitmq"
assert_has_services "what-if-tool" "postgres"
assert_lacks_services "sws" "kafka kafka-topics rabbitmq postgres"
# A secret is only required by the component that uses it (Compose interpolates every
# service, so the check runs when the container starts, not in `config`).
assert_config_ok "semantic-bus" "RABBITMQ_PASSWORD= POSTGRES_PASSWORD= SWS_ADAPTER_PROFILE="
assert_rendered_contains "context-awareness" "RABBITMQ_PASSWORD must be set in .env"
assert_rendered_contains "what-if-tool" "POSTGRES_PASSWORD must be set in .env"
assert_rendered_contains "semantic-bus" "EXTERNAL://localhost:9094"
assert_rendered_contains "semantic-bus" '"published": "9094"'
# Security: brokers listen on localhost unless the site opens them; Kafka's external listener needs a login
assert_rendered_contains "semantic-bus" '"host_ip": "127.0.0.1"'
assert_rendered_contains "semantic-bus" "EXTERNAL:SASL_PLAINTEXT"
assert_rendered_contains "semantic-bus" "external listener disabled"
assert_rendered_contains "context-awareness" '"host_ip": "127.0.0.1"'
# an .env without the bind settings must stay localhost-only (fail closed)
assert_rendered_contains_with "semantic-bus" "BIND_ADDRESS=" '"host_ip": "127.0.0.1"'
assert_rendered_contains_with "context-awareness" "BIND_ADDRESS=" '"host_ip": "127.0.0.1"'
# relative CONFIG_DIR resolves from the repo root, not from infra/
assert_rendered_contains "semantic-bus" "\"source\": \"$ROOT/examples/default"

# Task 3: SWS and adapter; selecting the adapter brings SWS
assert_services "sws" "gateway sws"
assert_services "sws-adapter" "gateway sws sws-adapter"
assert_rendered_contains "sws-adapter" '"SWS_URL": "http://sws:8080"'
assert_rendered_contains "sws-adapter" '"SPRING_PROFILES_ACTIVE": "logistics-real-time-adaption"'
assert_rendered_contains "sws" '"SWS_SCENARIO": "default"'
assert_rendered_contains "sws" '--spring.config.location=file:/config/application-$${SWS_SCENARIO}.yml'
assert_rendered_contains "sws" '"published": "8080"'
assert_rendered_contains "sws" '"platform": "linux/amd64"'  # image is amd64-only
assert_rendered_contains "sws-adapter" '"published": "8081"'
assert_rendered_contains "sws-adapter" "SWS_ADAPTER_PROFILE must be set in .env"
# SWS reports healthy only once it listens, so --wait and the gateway see it ready
assert_rendered_contains "sws" ':1F90 [0-9A-F]+:[0-9A-F]+ 0A '

# Bus-to-SWS bridge: starts SWS, built here until published, agriculture defaults, overridable
assert_services "sws-bus-bridge" "gateway sws sws-bus-bridge"
assert_rendered_contains "sws-bus-bridge" '"image": "ghcr.io/ai4work-project/sws-bus-bridge:1.0.1"'
assert_rendered_contains "sws-bus-bridge" 'components/sws-bus-bridge'
assert_rendered_contains "sws-bus-bridge" '"published": "8006"'
assert_rendered_contains "sws-bus-bridge" '"BRIDGE_INPUT_TOPIC": "agri.box.requests.semantic"'
assert_rendered_contains "sws-bus-bridge" '"BRIDGE_KEY": "agri:boxId"'
assert_rendered_contains_with "sws-bus-bridge" "SWS_BUS_BRIDGE_INPUT_TOPIC=site.semantic" '"BRIDGE_INPUT_TOPIC": "site.semantic"'

# The bus switches shipped routes on only when told to
assert_rendered_contains "semantic-bus" '"SEMBUS_ENABLE_ROUTES": ""'
assert_rendered_contains_with "semantic-bus" "SEMBUS_ENABLE_ROUTES=agriculture-box-transport" '"SEMBUS_ENABLE_ROUTES": "agriculture-box-transport"'

# Task 4: semantic bus waits for its topics
assert_services "semantic-bus" "gateway kafka kafka-topics semantic-bus"
assert_rendered_contains "semantic-bus" '"SEMBUS_BOOTSTRAP_SERVERS": "kafka:9092"'
assert_rendered_contains "semantic-bus" '"condition": "service_completed_successfully"'  # only the bus waits on the topics job
assert_rendered_contains "semantic-bus" '"SEMBUS_ARTEFACTS_DIR": "/artefacts"'
assert_rendered_contains "semantic-bus" '"target": "/site"'
assert_rendered_contains "semantic-bus" '"published": "8082"'

# Task 5: context awareness; credentials come from .env into a rendered config
assert_services "context-awareness" "context-awareness context-awareness-config gateway rabbitmq"
assert_rendered_contains "context-awareness" "CONTEXT_AWARENESS_TOKEN must be set in .env"
assert_rendered_contains "context-awareness" '"target": "/opt/context-extraction/config"'
assert_config_ok "sws" "CONTEXT_AWARENESS_TOKEN="

# Task 6: LTA planners; both can run together on different host ports
assert_services "lta-sharp" "gateway lta-sharp"
assert_services "lta-arch" "gateway lta-arch lta-arch-adaptation"
assert_rendered_contains "lta-sharp,lta-arch" '"published": "8001"'
assert_rendered_contains "lta-sharp,lta-arch" '"published": "8002"'
assert_rendered_contains "lta-arch" '"published": "8007"'
assert_rendered_contains "lta-arch" '"ARCH_PLANNER_URL": "http://lta-arch:8000"'
[ "$(dc lta-arch config --format json 2>&1 | grep -o '"target": "/app/data"' | wc -l)" -eq 2 ] && ok "ARCH: both services use the data folder" || fail "ARCH: both services use the data folder"
assert_rendered_contains "lta-sharp" '"PRISM_JAVAMAXMEM": "8g"'
assert_rendered_contains "lta-sharp" '"target": "/var/lib/sharp/uploads"'

# Schedulers (human-aware task planners): published images, amd64, Kafka only when a topic is set
assert_rendered_contains "logistics-scheduler,manufacturing-scheduler,healthcare-scheduler" '"published": "8003"'
assert_rendered_contains "logistics-scheduler,manufacturing-scheduler,healthcare-scheduler" '"published": "8004"'
assert_rendered_contains "logistics-scheduler,manufacturing-scheduler,healthcare-scheduler" '"published": "8005"'
for s in logistics manufacturing healthcare; do
  S="$(tr a-z A-Z <<<"$s")"
  assert_services "$s-scheduler" "gateway $s-scheduler"
  assert_rendered_contains "$s-scheduler" "\"image\": \"ghcr.io/ai4work-project/$s-scheduler:1.0.0\""
  assert_rendered_contains "$s-scheduler" '"platform": "linux/amd64"'
  assert_rendered_contains "$s-scheduler" '"KAFKA_BOOTSTRAP_SERVER": ""'
  assert_rendered_contains_with "$s-scheduler" "${S}_SCHEDULER_KAFKA_TOPIC=$s.requests" '"KAFKA_BOOTSTRAP_SERVER": "kafka:9092"'
  assert_rendered_contains_with "$s-scheduler" "${S}_SCHEDULER_KAFKA_TOPIC=$s.requests" "\"KAFKA_TOPIC_${S}_INSTANCE\": \"$s.requests\""
done

# Task 7: what-if tool behind its own gateway; only the gateway is published
assert_services "what-if-tool" "gateway postgres what-if-api what-if-gateway what-if-ui"
assert_rendered_contains "what-if-tool" "WHATIF_JWT_SECRET must be set in .env"
assert_rendered_contains "what-if-tool" '"DATABASE_URL": "postgres://ai4work:test-only@postgres:5432/ai4work"'
assert_rendered_contains "what-if-tool" '"OLLAMA_URL": "http://host.docker.internal:11434"'
assert_rendered_contains "what-if-tool" '"published": "8090"'
n="$(dc what-if-tool config --format json | grep -c '"published"')"  # its own port and the gateway's
[ "$n" = "2" ] && ok "[what-if-tool] publishes exactly one port" || fail "[what-if-tool] publishes exactly one port" "got $n"
assert_config_ok "sws" "WHATIF_JWT_SECRET="

# Security: every published port listens on localhost unless BIND_ADDRESS opens it
for p in sws sws-adapter sws-bus-bridge semantic-bus context-awareness lta-sharp lta-arch what-if-tool logistics-scheduler manufacturing-scheduler healthcare-scheduler; do
  out="$(dc "$p" config --format json)"
  pub="$(grep -c '"published"' <<<"$out")"; loc="$(grep -c '"host_ip": "127.0.0.1"' <<<"$out")"
  [ "$pub" = "$loc" ] && ok "[$p] all $pub published ports on 127.0.0.1" || fail "[$p] all published ports on 127.0.0.1" "published=$pub localhost=$loc"
done
assert_rendered_contains_with "lta-arch" "BIND_ADDRESS=0.0.0.0" '"host_ip": "0.0.0.0"'

# Final review: the gateway's upstreams are settings shared with Helm
assert_rendered_contains "what-if-tool" '"WHATIF_API_UPSTREAM": "what-if-api:8000"'
assert_rendered_contains "what-if-tool" '"WHATIF_UI_UPSTREAM": "what-if-ui:80"'
grep -q 'what-if-api:8000\|what-if-ui:80' charts/ai4work/files/what-if-gateway.conf.template \
  && fail "gateway template has no hard-coded upstream hosts" || ok "gateway template has no hard-coded upstream hosts"

# An unreadable topics file (owner-only on Linux) is reported as such, not as missing
assert_rendered_contains "semantic-bus" "is not readable inside the container"

# ARCH depends on an amd64-only binary (up-aries): it must run as amd64 everywhere
assert_rendered_contains "lta-arch" '"platform": "linux/amd64"'

# What-if tool: the web app is a static build served by nginx (never Vite's development
# server); the backend runs behind a start step that prepares the database
n="$(dc what-if-tool config --format json | grep -c '"dev"')"
[ "$n" = "0" ] && ok "[what-if-tool] no development server" || fail "[what-if-tool] no development server" "found $n"
assert_rendered_contains "what-if-tool" "/usr/src/ai4work/start.ts"
assert_rendered_contains "what-if-tool" '"target": "/usr/src/app/uploads"'
t=charts/ai4work/files/what-if-gateway.conf.template
grep -q 'location /uploads/' $t && ok "gateway serves uploaded images from the API" || fail "gateway serves uploaded images from the API"
grep -q 'Host localhost\|connection_upgrade' $t && fail "gateway does not work around a development server" || ok "gateway does not work around a development server"

# Gateway: one entry point, local-only by default, routes for every component
assert_has_services "" "gateway"
assert_rendered_contains "" '"published": "8088"'
assert_rendered_contains "" '"host_ip": "127.0.0.1"'
assert_rendered_contains "" '"target": "/etc/nginx/templates/site-routes"'
assert_rendered_contains "" "$ROOT/examples/default/gateway/routes\""
gw_env="$(dc "" config --format json 2>&1)"
for v in $(grep -ho '\${[A-Z0-9_]*_UPSTREAM}' charts/ai4work/files/gateway/routes/*.conf.template 2>/dev/null | tr -d '${}' | sort -u); do
  [[ "$gw_env" == *"\"$v\": "* ]] && ok "[gateway] $v is set" || fail "[gateway] $v is set"
done
[ "$(ls charts/ai4work/files/gateway/routes/*.conf.template 2>/dev/null | wc -l)" -eq 14 ] && ok "[gateway] 14 built-in routes" || fail "[gateway] 14 built-in routes"
grep -q 'proxy_read_timeout 1200s;' charts/ai4work/files/gateway/proxy-common.conf 2>/dev/null && grep -q 'proxy_send_timeout 1200s;' charts/ai4work/files/gateway/proxy-common.conf \
  && ok "proxy timeouts are 1200s" || fail "proxy timeouts are 1200s"
# Gateway sign-in: off unless the deployer switches it on
assert_rendered_contains "" '"GATEWAY_AUTH": "off"'
assert_rendered_contains "" '"GATEWAY_PUBLIC_ROUTES": ""'
assert_rendered_contains "" '"OAUTH2_PROXY_UPSTREAM": "gateway-auth:4180"'
assert_rendered_contains_with "" "GATEWAY_AUTH=on GATEWAY_PUBLIC_ROUTES=rabbitmq,sws" '"GATEWAY_AUTH": "on"'
assert_rendered_contains_with "" "GATEWAY_AUTH=on GATEWAY_PUBLIC_ROUTES=rabbitmq,sws" '"GATEWAY_PUBLIC_ROUTES": "rabbitmq,sws"'
assert_rendered_contains "" '"target": "/docker-entrypoint.d/30-ai4work-auth.sh"'

# Sign-in service (oauth2-proxy): its own profile, no default secrets, reached only through the gateway
assert_services "gateway-auth" "gateway gateway-auth"
assert_rendered_contains "gateway-auth" '"image": "quay.io/oauth2-proxy/oauth2-proxy:v7.15.1"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_CLIENT_SECRET": ""'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_COOKIE_SECRET": ""'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_CLIENT_ID": "ai4work-gateway"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_REDIRECT_URL": "http://auth.localhost:8088/oauth2/callback"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_OIDC_ISSUER_URL": "http://auth.localhost:8088/realms/ai4work"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_LOGIN_URL": "http://auth.localhost:8088/realms/ai4work/protocol/openid-connect/auth"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_REDEEM_URL": "http://keycloak:8080/realms/ai4work/protocol/openid-connect/token"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_OIDC_JWKS_URL": "http://keycloak:8080/realms/ai4work/protocol/openid-connect/certs"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_COOKIE_DOMAINS": ".localhost"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_WHITELIST_DOMAINS": ".localhost:*"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_COOKIE_SECURE": "true"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_SKIP_JWT_BEARER_TOKENS": "true"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_SESSION_COOKIE_MINIMAL": "true"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_COOKIE_EXPIRE": "1h"'
assert_rendered_contains "gateway-auth" '"OAUTH2_PROXY_INSECURE_OIDC_ALLOW_UNVERIFIED_EMAIL": "true"'
assert_rendered_contains_with "gateway-auth" "BASE_DOMAIN=example.org GATEWAY_PORT=443 AUTH_PUBLIC_URL=https://auth.example.org" '"OAUTH2_PROXY_REDIRECT_URL": "https://auth.example.org/oauth2/callback"'
assert_rendered_contains_with "gateway-auth" "AUTH_ISSUER_URL=https://sso.example.org/realms/site AUTH_BACKCHANNEL_URL=https://sso.example.org/realms/site" '"OAUTH2_PROXY_REDEEM_URL": "https://sso.example.org/realms/site/protocol/openid-connect/token"'
n="$(dc gateway-auth config --format json 2>/dev/null | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["services"]["gateway-auth"].get("ports", [])))')"
[ "$n" = 0 ] && ok "[gateway-auth] publishes no port" || fail "[gateway-auth] publishes no port" "ports=$n"
assert_config_ok "sws" "AUTH_CLIENT_SECRET= AUTH_COOKIE_SECRET="

# Bundled Keycloak: production mode, secrets checked at start, admin console on this machine only
assert_services "keycloak" "gateway keycloak keycloak-db"
assert_rendered_contains "keycloak" "keycloak: KEYCLOAK_ADMIN_PASSWORD must be set in .env"
assert_rendered_contains "keycloak" "keycloak: AUTH_CLIENT_SECRET must be set in .env"
assert_rendered_contains "keycloak" "keycloak-db: KEYCLOAK_DB_PASSWORD must be set in .env"
assert_config_ok "sws" "KEYCLOAK_ADMIN_PASSWORD= KEYCLOAK_DB_PASSWORD="
# Opening only the gateway: its own listen address; component ports stay on this machine
hosts="$(env GATEWAY_BIND_ADDRESS=0.0.0.0 bash -c "$(declare -f dc); dc sws config --format json" 2>/dev/null | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]; print(s["gateway"]["ports"][0]["host_ip"], s["sws"]["ports"][0]["host_ip"])')"
[ "$hosts" = "0.0.0.0 127.0.0.1" ] && ok "GATEWAY_BIND_ADDRESS opens only the gateway" || fail "GATEWAY_BIND_ADDRESS opens only the gateway" "gateway, sws: $hosts"
hosts="$(env BIND_ADDRESS=0.0.0.0 bash -c "$(declare -f dc); dc sws config --format json" 2>/dev/null | python3 -c 'import json,sys; s=json.load(sys.stdin)["services"]; print(s["gateway"]["ports"][0]["host_ip"])')"
[ "$hosts" = "0.0.0.0" ] && ok "the gateway still follows BIND_ADDRESS" || fail "the gateway still follows BIND_ADDRESS" "$hosts"
assert_rendered_contains "keycloak" '"start",'
kc="$(dc keycloak config --format json 2>&1)"
[[ "$kc" != *"start-dev"* ]] && ok "[keycloak] not in development mode" || fail "[keycloak] not in development mode"
assert_rendered_contains "keycloak" '"--hostname=http://auth.localhost:8088"'
assert_rendered_contains "keycloak" '"--hostname-admin=http://localhost:8089"'
assert_rendered_contains "keycloak" '"target": "/opt/keycloak/data/import/realm-ai4work.json"'
assert_rendered_contains "keycloak" '"AI4WORK_GATEWAY_REDIRECT_URI": "http://auth.localhost:8088/oauth2/callback"'
assert_rendered_contains_with "keycloak" "BIND_ADDRESS=0.0.0.0" '"host_ip": "127.0.0.1",
          "target": 8080,
          "published": "8089"'

finish
