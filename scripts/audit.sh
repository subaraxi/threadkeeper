#!/usr/bin/env bash
set -euo pipefail

# Generic secret and local-path hygiene check for the public repository.

SECRET_REGEX='AIza[0-9A-Za-z_-]{20,}|ghp_[0-9A-Za-z]{20,}|glpat-[0-9A-Za-z_-]{15,}|sk-[A-Za-z0-9]{20,}|/home/[A-Za-z0-9_.-]+|/var/home/[A-Za-z0-9_.-]+'

echo "Checking working tree for leaked secrets or hardcoded home paths..."
if grep -rnE --exclude-dir=.git --exclude-dir=dist --exclude=threadkeep --exclude='audit.sh' "$SECRET_REGEX" .; then
    echo "FAIL: potential secret or local home path found." >&2
    exit 1
fi

echo "PASS: generic public hygiene check passed."
