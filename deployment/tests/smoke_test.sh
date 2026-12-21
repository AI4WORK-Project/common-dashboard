#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
# Runtime smoke test: starts real containers, checks them, removes them (volumes too).
# Needs Docker and network access; components whose image is PENDING are skipped.
source "$(dirname "$0")/lib.sh"
export SWS_PORT=18080 KAFKA_EXTERNAL_PORT=19094 GATEWAY_PORT=18088
if [ "$(uname)" = "Linux" ]; then export KAFKA_EXTERNAL_HOST=localhost; NET="--network host"
else export KAFKA_EXTERNAL_HOST=host.docker.internal; NET=""; fi
PROFILES="sws,semantic-bus,sws-bus-bridge"
cleanup() { dc "$PROFILES" down -v >/dev/null 2>&1; }
trap cleanup EXIT

# SWS answers a sliding decision with the bundled sample
dc sws up -d --wait sws >/dev/null 2>&1 && ok "sws starts" || fail "sws starts" "$(dc sws logs sws 2>&1 | tail -3)"
ans=""
for _ in $(seq 1 40); do
  ans="$(curl -s -X POST "localhost:$SWS_PORT/sliding-decision" -H 'Content-Type: application/json' \
    -d '{"decisionStatus":"Sliding Decision Request","slidingDecisionInputParameters":{"numberOfTrucksInQueue":7,"positionOfTruckToBePrioritized":5,"materialUrgency":30,"operationalWorkload":80}}')"
  [[ "$ans" == *"Sliding Decision Response"* ]] && break; sleep 3
done
[[ "$ans" == *"Sliding Decision Response"* ]] && ok "sws answers a sliding decision" || fail "sws answers a sliding decision" "$ans"

# The same request through the gateway, at SWS's own address
dc sws up -d gateway >/dev/null 2>&1
gw=""
for _ in $(seq 1 20); do
  gw="$(curl -s -X POST "localhost:$GATEWAY_PORT/sliding-decision" -H 'Host: sws.localhost' -H 'Content-Type: application/json' \
    -d '{"decisionStatus":"Sliding Decision Request","slidingDecisionInputParameters":{"numberOfTrucksInQueue":7,"positionOfTruckToBePrioritized":5,"materialUrgency":30,"operationalWorkload":80}}')"
  [[ "$gw" == *"Sliding Decision Response"* ]] && break; sleep 1
done
[[ "$gw" == *"Sliding Decision Response"* ]] && [ "$gw" = "$ans" ] && ok "[gateway] SWS answers through the gateway" || fail "[gateway] SWS answers through the gateway" "$gw"

# Kafka: topics created; a site system outside Docker publishes with the login; containers read it
dc semantic-bus up -d --wait kafka >/dev/null 2>&1 && ok "kafka starts" || fail "kafka starts"
dc semantic-bus up kafka-topics --exit-code-from kafka-topics >/dev/null 2>&1 && ok "topics job succeeds" || fail "topics job succeeds"
props="$(mktemp)"; trap 'rm -f "$props"; cleanup' EXIT
chmod a+r "$props"  # mktemp makes it owner-only; the Kafka image runs as uid 1000
printf 'security.protocol=SASL_PLAINTEXT\nsasl.mechanism=PLAIN\nsasl.jaas.config=org.apache.kafka.common.security.plain.PlainLoginModule required username="ai4work" password="test-only";\n' > "$props"
pout="$(echo smoke-message | docker run --rm -i $NET -v "$props:/c.p:ro" apache/kafka:4.3.2 \
  /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server "$KAFKA_EXTERNAL_HOST:$KAFKA_EXTERNAL_PORT" \
  --command-config /c.p --topic mfg.schedule.output 2>&1)" && ok "site system publishes with login" || fail "site system publishes with login" "$(tail -3 <<<"$pout")"
got="$(dc semantic-bus exec -T kafka /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server kafka:9092 \
  --topic mfg.schedule.output --from-beginning --max-messages 1 --timeout-ms 20000 2>/dev/null)"
[ "$got" = "smoke-message" ] && ok "containers read it on kafka:9092" || fail "containers read it on kafka:9092" "got [$got]"

# Running up again changes nothing and fails nothing (topics already exist)
dc semantic-bus up kafka-topics --exit-code-from kafka-topics >/dev/null 2>&1 && ok "topics job is idempotent" || fail "topics job is idempotent"

# A topics file written on Windows (CRLF, no final newline) works, last topic included
win="$(mktemp -d)"; printf 'win.first 1\r\nwin.last 1 retention.ms=86400000' > "$win/kafka-topics.txt"
chmod a+rx "$win"; chmod a+r "$win/kafka-topics.txt"  # mktemp makes them owner-only
tout="$(CONFIG_DIR="$win" dc semantic-bus up kafka-topics --exit-code-from kafka-topics 2>&1)" && ok "CRLF topics file accepted" || fail "CRLF topics file accepted" "$(tail -3 <<<"$tout")"
topics="$(dc semantic-bus exec -T kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server kafka:9092 --list 2>/dev/null)"
[[ "$topics" == *"win.last"* ]] && ok "last line without newline is created" || fail "last line without newline is created" "$topics"

# Without an external password Kafka still runs, for the stack only
dc semantic-bus down -v >/dev/null 2>&1
KAFKA_EXTERNAL_PASSWORD= dc semantic-bus up -d --wait kafka >/dev/null 2>&1 && ok "kafka runs without an external password" || fail "kafka runs without an external password" "$(dc semantic-bus logs kafka 2>&1 | tail -2)"
klog="$(dc semantic-bus logs kafka 2>&1)"; [[ "$klog" == *"external listener disabled"* ]] && ok "kafka says the external listener is off" || fail "kafka says the external listener is off"

# semantic bus itself, once it has a released image
if grep -q '^SEMBUS_TAG=PENDING' .env.example; then echo "skip - semantic-bus image PENDING"
else
  # the released tag, not test.env's placeholder: this check runs the real image
  tag="$(grep '^SEMBUS_TAG=' .env.example | cut -d= -f2)"
  bout="$(SEMBUS_TAG="$tag" dc semantic-bus up -d --wait semantic-bus 2>&1)" && ok "semantic bus starts" || fail "semantic bus starts" "$(tail -3 <<<"$bout")"
fi

# Bus-to-SWS bridge: a validated agriculture message in, an SWS decision out (bridge built from this repository)
kt() { dc semantic-bus exec -T kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server kafka:9092 "$@"; }
for t in agri.box.requests.semantic agri.sws.decisions; do kt --create --if-not-exists --topic "$t" --partitions 1 >/dev/null 2>&1; done
bout="$(SWS_SCENARIO=agriculture dc "$PROFILES" up -d --wait sws sws-bus-bridge 2>&1)" && ok "bridge starts with SWS (agriculture)" || fail "bridge starts with SWS (agriculture)" "$(tail -3 <<<"$bout")"
msg='{"@context":{"agri":"https://ontology.ai4work.eu/agri#"},"@graph":[{"@id":"d:agri/transport/box-0017","agri:boxId":"box-0017","agri:distanceToCollectionPoint":{"@value":"250"}},{"@id":"d:agri/worker/w-03","agri:fatigueLevel":{"@value":"80"}},{"@id":"d:agri/drone/d-1","agri:batteryLevel":{"@value":"80"},"agri:isAvailable":{"@value":"true"}}]}'
printf '%s\n' "$msg" | dc semantic-bus exec -T kafka /opt/kafka/bin/kafka-console-producer.sh --bootstrap-server kafka:9092 --topic agri.box.requests.semantic >/dev/null 2>&1
dec="$(dc semantic-bus exec -T kafka /opt/kafka/bin/kafka-console-consumer.sh --bootstrap-server kafka:9092 --topic agri.sws.decisions \
  --from-beginning --max-messages 1 --timeout-ms 90000 2>/dev/null)"
[[ "$dec" == *'"id": "box-0017"'*'"droneShouldCarryTheBox"'* ]] && ok "bridge publishes SWS's decision" || fail "bridge publishes SWS's decision" "$dec"
finish
