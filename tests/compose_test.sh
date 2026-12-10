#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"

# Task 1: nothing selected -> nothing runs
assert_services "" ""

finish
