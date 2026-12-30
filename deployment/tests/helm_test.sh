#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Helm chart checks (CI-only).
source "$(dirname "$0")/lib.sh"
C=charts/ai4work
render() { helm template ai4work "$C" --namespace ai4work "$@" 2>&1; }
count_kind() { grep -c "^kind: $1\$" <<<"$2"; }
assert_eq() { [ "$2" = "$3" ] && ok "$1" || fail "$1" "expected [$3] got [$2]"; }
assert_has() { [[ "$2" == *"$3"* ]] && ok "$1" || fail "$1" "missing: $3"; }
assert_render_fails() { local out; out="$(render "${@:3}")" && { fail "$1" "rendered without error"; return; }; assert_has "$1" "$out" "$2"; }

helm dependency build "$C" >/dev/null 2>&1
out="$(helm lint "$C" 2>&1)" && ok "helm lint" || fail "helm lint" "$(tail -3 <<<"$out")"

# Nothing selected -> only the gateway (the entry point) runs
out="$(render)" && ok "defaults render" || fail "defaults render" "$(tail -2 <<<"$out")"
assert_eq "defaults render only the gateway Deployment" "$(count_kind Deployment "$out")" 1
assert_eq "defaults render no StatefulSet" "$(count_kind StatefulSet "$out")" 0

# one simple component
out="$(render --set sws.enabled=true --set sws.configFrom.configMap=sws-config)"
assert_eq "sws -> one Deployment, plus the gateway" "$(count_kind Deployment "$out")" 2
assert_has "sws Deployment name" "$out" "name: ai4work-sws"
assert_eq "sws -> no StatefulSet (no broker)" "$(count_kind StatefulSet "$out")" 0
assert_has "sws mounts site ConfigMap" "$out" "name: sws-config"
assert_has "sws runs on amd64 nodes" "$out" "kubernetes.io/arch: amd64"

# a component that needs RabbitMQ brings it, and needs its password
assert_render_fails "context-awareness without password fails" "secrets.rabbitmqPassword is required" --set contextAwareness.enabled=true
out="$(render --set contextAwareness.enabled=true --set secrets.rabbitmqPassword=x --set contextAwareness.configFrom.secret=ca-config)"
assert_has "context-awareness brings RabbitMQ" "$out" "name: ai4work-rabbitmq"

# what-if brings Postgres and needs both secrets
assert_render_fails "what-if without JWT secret fails" "secrets.whatIfJwtSecret is required" --set whatIfApi.enabled=true --set secrets.postgresPassword=x
out="$(render --set whatIfApi.enabled=true --set whatIfUi.enabled=true --set whatIfGateway.enabled=true --set secrets.postgresPassword=x --set secrets.whatIfJwtSecret=y --set whatIfApi.publicUrl=http://w --set whatIfGateway.env.OLLAMA_URL=http://o)"
assert_has "what-if brings Postgres" "$out" "name: ai4work-postgres"
assert_has "gateway gets its nginx template" "$out" "default.conf.template"
assert_has "gateway forwards only the Ollama calls the app uses" "$out" "location ~ ^/ollama/api/(generate|chat|tags)$"
assert_has "gateway refuses every other Ollama call" "$out" "location /ollama/ { return 403; }"

# settings a component cannot run without are checked at install time
assert_render_fails "sws needs its site ConfigMap" "sws.configFrom.configMap is required" --set sws.enabled=true
assert_render_fails "adapter needs its profile" "swsAdapter.env.SPRING_PROFILES_ACTIVE is required" --set swsAdapter.enabled=true
assert_render_fails "what-if API needs its public URL" "whatIfApi.publicUrl is required" --set whatIfApi.enabled=true --set secrets.postgresPassword=x --set secrets.whatIfJwtSecret=y
assert_render_fails "gateway needs the Ollama URL" "whatIfGateway.env.OLLAMA_URL is required" --set whatIfGateway.enabled=true
out="$(helm lint "$C" -f "$C/values-example.yaml" 2>&1)" && ok "lint with values-example.yaml" || fail "lint with values-example.yaml" "$(tail -3 <<<"$out")"

# Task 9: semantic bus brings Kafka and the topics job, and talks to the in-chart Kafka
out="$(render --set semanticBus.enabled=true --set 'kafka.topics={mfg.schedule.output 3}')"
assert_has "bus Deployment (named after the release by its own chart)" "$out" "image: \"ghcr.io/ai4work-project/ai4work-semantic-bus-pipeline:1.1.0\""
assert_has "Kafka StatefulSet" "$out" "name: ai4work-kafka"
assert_eq "topics Job" "$(count_kind Job "$out")" 1
assert_has "bus bootstrap is in-chart Kafka" "$out" 'value: "ai4work-kafka:9092"'
assert_has "topics come from values" "$out" "mfg.schedule.output 3"
assert_eq "Kafka is fenced by a NetworkPolicy" "$(count_kind NetworkPolicy "$(render --set semanticBus.enabled=true --set 'kafka.topics={t 1}' --set semanticBus.networkPolicy.enabled=false)")" 1
assert_has "only this release's pods may reach Kafka" "$out" "name: ai4work-kafka-allow-release"
assert_render_fails "bus without topics fails" "kafka.topics is required" --set semanticBus.enabled=true

# Final review fixes
all="$(render --set sws.enabled=true --set sws.configFrom.configMap=c --set swsAdapter.enabled=true --set swsAdapter.env.SPRING_PROFILES_ACTIVE=p \
  --set contextAwareness.enabled=true --set contextAwareness.configFrom.secret=s --set secrets.rabbitmqPassword=x \
  --set ltaSharp.enabled=true --set ltaArch.enabled=true --set whatIfUi.enabled=true --set whatIfApi.enabled=true --set whatIfGateway.enabled=true \
  --set secrets.postgresPassword=x --set secrets.whatIfJwtSecret=y --set whatIfApi.publicUrl=http://w --set whatIfGateway.env.OLLAMA_URL=http://o \
  --set semanticBus.enabled=true --set 'kafka.topics={t 1}')"
badnames="$(grep -oE '(^  name: |^        - name: |app.kubernetes.io/name: )[^,} ]+' <<<"$all" | sed -E 's/.*: //' | grep -E '[A-Z]' | sort -u)"
[ -z "$badnames" ] && ok "every Kubernetes name is lowercase" || fail "every Kubernetes name is lowercase" "$badnames"
assert_has "adapter Service is ai4work-sws-adapter" "$all" "name: ai4work-sws-adapter"
assert_has "gateway reaches the API Service" "$all" 'value: "ai4work-what-if-api:8000"'
assert_has "gateway reaches the UI Service" "$all" 'value: "ai4work-what-if-ui:80"'
! grep -qE '^ +- dev$' <<<"$all" && ok "what-if UI runs no development server" || fail "what-if UI runs no development server"
assert_has "what-if API prepares its database on start" "$all" '/usr/src/ai4work/start.ts'
assert_has "what-if uploads are kept" "$all" 'mountPath: /usr/src/app/uploads'
grep -qE "^ +securityContext: \{fsGroup: 1000\}( |$)" <<<"$all" && ok "Kafka volume writable by its user (uid 1000)" || fail "Kafka volume writable by its user (uid 1000)"

# Schedulers: the shared component chart, amd64 nodes, Kafka only when configured
sch="$(render --set logisticsScheduler.enabled=true --set manufacturingScheduler.enabled=true --set healthcareScheduler.enabled=true)"
for s in logistics manufacturing healthcare; do
  assert_has "$s scheduler Service" "$sch" "name: ai4work-$s-scheduler"
  assert_has "$s scheduler image pinned" "$sch" "image: \"ghcr.io/ai4work-project/$s-scheduler:1.0.0\""
done
assert_eq "schedulers listen on 5000" "$(grep -c 'containerPort: 5000' <<<"$sch")" 3
assert_eq "schedulers on amd64 nodes" "$(grep -c 'kubernetes.io/arch: amd64' <<<"$sch")" 3
! grep -q KAFKA_BOOTSTRAP_SERVER <<<"$sch" && ok "schedulers: Kafka off by default" || fail "schedulers: Kafka off by default"

# ARCH: planner and adaptation in one pod, sharing the data folder
ar="$(render --set ltaArch.enabled=true --set ltaArch.image.tag=t --set ltaArch.image.repository=r/lta-arch)"
assert_has "ARCH planner image" "$ar" 'image: "r/lta-arch:t"'
assert_has "ARCH adaptation image follows the planner's" "$ar" "image: 'r/lta-arch-adaptation:t'"
assert_eq "both ARCH containers mount the data folder" "$(grep -c 'mountPath: /app/data' <<<"$ar")" 2
assert_has "adaptation port on the Service" "$ar" "targetPort: adaptation"
assert_eq "other components get no extra port" "$(grep -c 'targetPort: adaptation' <<<"$all")" 1

# Bus-to-SWS bridge, SWS readiness, bus routes switched on at deployment
br="$(render --set sws.enabled=true --set sws.configFrom.configMap=c --set swsBusBridge.enabled=true \
  --set semanticBus.enabled=true --set semanticBus.enableRoutes=agriculture-box-transport --set 'kafka.topics[0]=agri.box.requests 1')"
assert_has "bridge Service" "$br" "name: ai4work-sws-bus-bridge"
assert_has "bridge image pinned" "$br" 'image: "ghcr.io/ai4work-project/sws-bus-bridge:1.0.1"'
assert_has "bridge ready on /health" "$br" "path: /health"
assert_has "bridge calls this release's SWS" "$br" 'value: "http://ai4work-sws:8080"'
assert_has "SWS ready once it listens" "$(grep -A1 'tcpSocket:$' <<<"$br")" "port: http"
assert_has "bus route switched on" "$br" 'value: "agriculture-box-transport"'
! grep -q SEMBUS_ENABLE_ROUTES <<<"$(render --set semanticBus.enabled=true --set 'kafka.topics[0]=t 1')" \
  && ok "bus: no routes switched on by default" || fail "bus: no routes switched on by default"

# Gateway: the same files as Compose, on by default, Ingress optional
gw="$(render)"
assert_has "gateway on by default" "$gw" "name: ai4work-gateway"
assert_has "gateway Service on port 80" "$gw" "port: 80"
for f in charts/ai4work/files/gateway/routes/*.conf.template; do
  line="$(grep -m1 'server_name' "$f" | sed 's/^ *//')"
  assert_has "gateway uses the same file as Compose: $(basename "$f")" "$gw" "$line"
done
assert_has "upstreams are full names" "$gw" 'value: "ai4work-sws.ai4work.svc.cluster.local:8080"'
assert_has "semantic bus upstream follows its chart's naming" "$gw" 'value: "ai4work.ai4work.svc.cluster.local:8080"'
assert_has "RabbitMQ upstream uses the fixed broker name" "$gw" 'value: "ai4work-rabbitmq.ai4work.svc.cluster.local:15672"'
for v in $(grep -ho '\${[A-Z0-9_]*_UPSTREAM}' charts/ai4work/files/gateway/routes/*.conf.template | tr -d '${}' | sort -u); do
  assert_has "[gateway] $v is set on Kubernetes" "$gw" "- name: $v"
done
assert_has "landing script is executable" "$gw" "mode: 0755"
assert_eq "no Ingress by default" "$(count_kind Ingress "$gw")" 0
ing="$(render --set gateway.ingress.enabled=true --set gateway.baseDomain=example.org --set gateway.ingress.tlsSecret=t)"
assert_has "Ingress covers the domain" "$ing" 'host: "example.org"'
assert_has "Ingress covers its subdomains" "$ing" 'host: "*.example.org"'
assert_has "Ingress uses the TLS secret" "$ing" "secretName: t"
assert_has "BASE_DOMAIN follows gateway.baseDomain" "$ing" 'value: "example.org"'
assert_has "Ingress allows 50 MB uploads (ingress-nginx)" "$ing" 'nginx.ingress.kubernetes.io/proxy-body-size: 50m'
assert_has "Ingress allows 20-minute requests (ingress-nginx)" "$ing" 'nginx.ingress.kubernetes.io/proxy-read-timeout: "1200"'
ann="$(render --set gateway.ingress.enabled=true --set gateway.baseDomain=example.org --set gateway.ingress.annotations.my-controller/limit=big)"
assert_has "Ingress annotations can be set" "$ann" 'my-controller/limit: big'
site="$(render --set gateway.siteRoutesConfigMap=my-routes)"
assert_has "site routes ConfigMap used when given" "$site" "name: my-routes"
assert_has "site routes mounted where Compose mounts them" "$site" "mountPath: /etc/nginx/templates/site-routes"
# Gateway sign-in: off by default, the same files as Compose
assert_has "sign-in off by default" "$gw" $'name: GATEWAY_AUTH\n              value: "off"'
assert_has "sign-in switch script is in the ConfigMap" "$gw" "30-ai4work-auth.sh: |-"
assert_has "sign-in files are in the ConfigMap" "$gw" "auth-on.conf: |-"
assert_eq "both entrypoint scripts are executable" "$(grep -c 'mode: 0755' <<<"$gw")" 2
assert_has "nginx include files mounted where Compose mounts them" "$gw" "mountPath: /etc/nginx/ai4work"
auth="$(render --set gateway.auth.enabled=true --set secrets.authClientSecret=c --set secrets.authCookieSecret=k --set 'gateway.auth.publicRoutes={rabbitmq,sws}')"
assert_has "gateway.auth.enabled switches sign-in on" "$auth" $'name: GATEWAY_AUTH\n              value: "on"'
assert_has "public routes passed as a list" "$auth" $'name: GATEWAY_PUBLIC_ROUTES\n              value: "rabbitmq,sws"'
assert_has "gateway reaches the sign-in service by its full name" "$auth" 'value: "ai4work-gateway-auth.ai4work.svc.cluster.local:4180"'
# Sign-in service (oauth2-proxy)
assert_eq "no sign-in service by default" "$(grep -c 'name: ai4work-gateway-auth$' <<<"$gw")" 0
assert_render_fails "sign-in needs the client secret" "secrets.authClientSecret is required" --set gateway.auth.enabled=true
assert_render_fails "sign-in needs the cookie secret" "secrets.authCookieSecret is required" --set gateway.auth.enabled=true --set secrets.authClientSecret=c
GA=(--set gateway.auth.enabled=true --set secrets.authClientSecret=t-client --set secrets.authCookieSecret=t-cookie-0123456789abcdef012345)
ga="$(render "${GA[@]}")"
assert_has "sign-in service Deployment" "$ga" $'kind: Deployment\nmetadata:\n  name: ai4work-gateway-auth'
assert_has "sign-in service Service on 4180" "$ga" "port: 4180"
assert_has "sign-in service image pinned" "$ga" 'image: "quay.io/oauth2-proxy/oauth2-proxy:v7.15.1"'
assert_has "client secret read from the Secret" "$ga" $'name: OAUTH2_PROXY_CLIENT_SECRET\n              valueFrom: {secretKeyRef: {name: ai4work-secrets, key: authClientSecret}}'
assert_has "cookie secret read from the Secret" "$ga" $'name: OAUTH2_PROXY_COOKIE_SECRET\n              valueFrom: {secretKeyRef: {name: ai4work-secrets, key: authCookieSecret}}'
assert_has "callback on the sign-in address" "$ga" 'value: "http://auth.localhost/oauth2/callback"'
assert_has "cookie for every component address" "$ga" 'value: ".localhost"'
assert_has "session cookie holds no tokens" "$ga" $'name: OAUTH2_PROXY_SESSION_COOKIE_MINIMAL, value: "true"'
assert_has "sessions end after an hour" "$ga" $'name: OAUTH2_PROXY_COOKIE_EXPIRE, value: "1h"'
assert_has "programs' tokens need no verified email" "$ga" $'name: OAUTH2_PROXY_INSECURE_OIDC_ALLOW_UNVERIFIED_EMAIL, value: "true"'
tls="$(render "${GA[@]}" --set gateway.baseDomain=example.org --set gateway.ingress.enabled=true --set gateway.ingress.tlsSecret=t)"
assert_has "callback uses https behind a TLS Ingress" "$tls" 'value: "https://auth.example.org/oauth2/callback"'
ext="$(render "${GA[@]}" --set gateway.auth.issuerUrl=https://sso.example.org/realms/site)"
assert_has "an existing Keycloak: tokens fetched from it" "$ext" 'value: "https://sso.example.org/realms/site/protocol/openid-connect/token"'
# Bundled Keycloak
KC=(--set keycloak.enabled=true --set secrets.authClientSecret=c)
assert_render_fails "Keycloak needs the admin password" "keycloak.adminPassword is required" "${KC[@]}"
assert_render_fails "Keycloak needs the database password" "keycloak.postgres.password is required" "${KC[@]}" --set keycloak.adminPassword=a
assert_render_fails "Keycloak needs the gateway client's secret" "secrets.authClientSecret is required" --set keycloak.enabled=true --set keycloak.adminPassword=a --set keycloak.postgres.password=d
kc="$(render "${KC[@]}" --set keycloak.adminPassword=t-admin --set keycloak.postgres.password=t-db)"
assert_has "Keycloak Deployment" "$kc" $'kind: Deployment\nmetadata:\n  name: ai4work-keycloak'
assert_has "Keycloak database" "$kc" $'kind: StatefulSet\nmetadata:\n  name: ai4work-keycloak-db'
assert_has "Keycloak in production mode" "$kc" '- start'
[[ "$kc" != *"start-dev"* ]] && ok "Keycloak not in development mode" || fail "Keycloak not in development mode"
assert_has "Keycloak admin password from the Secret" "$kc" $'name: KC_BOOTSTRAP_ADMIN_PASSWORD\n              valueFrom: {secretKeyRef: {name: ai4work-secrets, key: keycloakAdminPassword}}'
assert_has "realm registers the password-change action" "$kc" '"providerId": "UPDATE_PASSWORD", "enabled": true'
assert_has "tokens carry the gateway's audience" "$kc" '"included.client.audience": "ai4work-gateway"'
assert_has "Keycloak's public address" "$kc" '--hostname=http://auth.localhost'
assert_has "admin console at the port-forward address" "$kc" '--hostname-admin=http://localhost:8080'
assert_has "admin console address can be changed" "$(render "${KC[@]}" --set keycloak.adminPassword=a --set keycloak.postgres.password=d --set keycloak.adminUrl=http://localhost:18189)" '--hostname-admin=http://localhost:18189'
kca="$(render "${KC[@]}" --set keycloak.adminPassword=a --set keycloak.postgres.password=d --set gateway.auth.enabled=true --set secrets.authCookieSecret=k)"
assert_has "sign-in service reaches the bundled Keycloak inside the cluster" "$kca" 'value: "http://ai4work-keycloak.ai4work.svc.cluster.local:8080/realms/ai4work/protocol/openid-connect/token"'
[[ "$(render "${KC[@]}" --set keycloak.adminPassword=a --set keycloak.postgres.password=d --set gateway.ingress.enabled=true --set gateway.baseDomain=example.org)" != *"/admin"* ]] \
  && ok "no Ingress or route for the Keycloak admin console" || fail "no Ingress or route for the Keycloak admin console"
off="$(render --set gateway.enabled=false)"
[[ "$off" != *"ai4work-gateway"* ]] && ok "gateway can be turned off" || fail "gateway can be turned off"

# Periscope's own chart, from ../periscope, with the tool manifests the docs pass
P=../periscope/deploy/chart/periscope
# The chart ships no usable secrets: the deployer gives them (here: test values)
PS=(--set auth.clientSecret=t-client --set keycloak.adminPassword=t-admin --set keycloak.postgres.password=t-db)
out="$(helm lint "$P" "${PS[@]}" 2>&1)" && ok "periscope chart: helm lint" || fail "periscope chart: helm lint" "$(tail -3 <<<"$out")"
pr="$(helm template periscope "$P" -n periscope "${PS[@]}" --set-file toolManifests.mongodb=../periscope/deploy/manifests/mongodb.yaml 2>&1)"
assert_has "periscope chart renders the server" "$pr" "kind: Deployment"
pv="$(sed -n 's/^appVersion: "\(.*\)"$/\1/p' "$P/Chart.yaml")"   # the version the release workflow publishes
assert_has "periscope chart uses the image the release publishes" "$pr" "image: \"ghcr.io/ai4work-project/periscope:${pv:?}\""
assert_has "periscope chart carries the given tool manifest" "$pr" "mongodb"

# Security defaults of the Periscope chart
for v in auth.clientSecret keycloak.adminPassword keycloak.postgres.password; do
  args=(); for a in "${PS[@]}"; do [[ "$a" == --set || "$a" == "$v="* ]] || args+=(--set "$a"); done
  out="$(helm template periscope "$P" "${args[@]}" 2>&1)" && fail "periscope: refuses to render without $v" "rendered" \
    || assert_has "periscope: refuses to render without $v" "$out" "$v"
done
[[ "$pr" != *'"username": "admin"'* && "$pr" != *'"value": "demo"'* ]] && ok "periscope: no demo logins by default" || fail "periscope: no demo logins by default"
demo="$(helm template periscope "$P" "${PS[@]}" --set keycloak.seedDemoUsers=true 2>&1)"
assert_has "periscope: demo logins only on request" "$demo" '"username": "demo"'
# Keycloak ignores "temporary" on realm import; only the required action forces the change
[ "$(grep -c '"requiredActions": \["UPDATE_PASSWORD"\]' <<<"$demo")" = 3 ] && ok "periscope: demo passwords must be changed at first login" || fail "periscope: demo passwords must be changed at first login"
# The realm's own required-action list replaces Keycloak's defaults: without this entry no password change is ever asked
grep -q '"providerId": "UPDATE_PASSWORD", "enabled": true' <<<"$pr" && ok "periscope: realm can force a password change" || fail "periscope: realm can force a password change"
[[ "$pr" != *"start-dev"* ]] && ok "periscope: Keycloak runs in production mode" || fail "periscope: Keycloak runs in production mode"
kcenv="$(grep -A2 'name: KEYCLOAK_ADMIN_PASSWORD' <<<"$pr")"
[[ "$kcenv" == *"secretKeyRef"* && "$pr" != *"value: \"t-admin\""* ]] && ok "periscope: Keycloak admin password comes from a Secret" || fail "periscope: Keycloak admin password comes from a Secret" "$kcenv"
kcing="$(perl -0777 -ne 'print grep { /kind: Ingress/ && /name: \S+-keycloak\n/ } split /^---$/m' <<<"$pr")"
[[ "$kcing" == *"path: /realms"* && "$kcing" != *"path: /admin"* && "$kcing" != *"path: /"$'\n'* ]] && ok "periscope: Keycloak admin console not on the Ingress" || fail "periscope: Keycloak admin console not on the Ingress" "$kcing"
role="$(awk '/kind: ClusterRole$/,/^---/' <<<"$pr")"
[[ -n "$role" && "$role" != *secrets* && "$role" != *configmaps* ]] && ok "periscope: no cluster-wide Secret or ConfigMap access" || fail "periscope: no cluster-wide Secret or ConfigMap access"

# Periscope deploys its cluster-map and metrics tools in its own namespace, with its own account
own="$(perl -0777 -ne 'print grep { /kind: Role\n/ } split /^---$/m' <<<"$pr")"
bind="$(perl -0777 -ne 'print grep { /kind: RoleBinding\n/ } split /^---$/m' <<<"$pr")"
[[ "$own" == *"namespace: periscope"* && "$own" == *'"secrets"'* && "$own" == *'"create"'* ]] && ok "periscope: own-namespace role in the chart" || fail "periscope: own-namespace role in the chart" "$own"
[[ "$bind" == *"name: periscope-periscope"$'\n'"    namespace: periscope"* ]] && ok "periscope: own-namespace role bound to the chart's account" || fail "periscope: own-namespace role bound to the chart's account" "$bind"

finish
