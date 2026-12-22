#!/usr/bin/env bash
set -euo pipefail

# Release candidates and unrelated tags do not belong to the stable channel.
export LC_ALL=C
awk '/^v[0-9]+\.[0-9]+\.[0-9]+$/' | sort -V | tail -n 1
