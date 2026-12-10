#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

# Task 1: nothing selected -> nothing runs
assert_services "" ""

# Task 2: shared brokers start only with the components that need them
assert_has_services "semantic-bus" "kafka kafka-topics"
assert_has_services "context-awareness" "rabbitmq"
assert_has_services "what-if-tool" "postgres"
assert_lacks_services "sws" "kafka kafka-topics rabbitmq postgres"
assert_config_fails "context-awareness" "RABBITMQ_PASSWORD=" "RABBITMQ_PASSWORD must be set"
assert_config_fails "what-if-tool" "POSTGRES_PASSWORD=" "POSTGRES_PASSWORD must be set"
assert_rendered_contains "semantic-bus" "EXTERNAL://localhost:9094"
assert_rendered_contains "semantic-bus" "published: \"9094\""
# relative CONFIG_DIR resolves from the repo root, not from infra/
assert_rendered_contains "semantic-bus" "source: $ROOT/examples/default"

finish
