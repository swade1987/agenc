#!/usr/bin/env bash
# Tests scripts/e2e-env.sh: the wrapper that sanitises the environment for
# `make e2e` and serialises runs per checkout. Needs no network, Rex or tmux.
# Runs under macOS's bash 3.2 as well as Linux bash.
set -u

script_dirpath="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
wrapper="${script_dirpath}/e2e-env.sh"

fixture_dirpath="$(mktemp -d)"
bg_pid=""
cleanup() {
    if [ -n "${bg_pid}" ]; then
        kill "${bg_pid}" 2>/dev/null || true
    fi
    # Only the fixture this run created.
    rm -rf "${fixture_dirpath}"
}
trap cleanup EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1"; failures=$((failures + 1)); }

# A bin directory holding a fake rex and a fake tool, so the test can show the
# wrapper hides rex without hiding its neighbours.
bin_dirpath="${fixture_dirpath}/bin with space"
mkdir -p "${bin_dirpath}"
printf '#!/bin/sh\necho fake-rex\n' > "${bin_dirpath}/rex"
printf '#!/bin/sh\necho fake-tool\n' > "${bin_dirpath}/faketool"
chmod +x "${bin_dirpath}/rex" "${bin_dirpath}/faketool"
test_path="${bin_dirpath}:/usr/bin:/bin"

run_wrapper() {
    # $1 = lock dirpath; remaining args = command
    local lock="$1"
    shift
    E2E_LOCK_DIRPATH="${lock}" PATH="${test_path}" "${wrapper}" "$@"
}

# 1. Inherited AGENC_* variables are gone inside.
out="$(AGENC_MISSION_SOURCE=bar AGENC_MISSION_UUID=x run_wrapper "${fixture_dirpath}/l1" /usr/bin/env 2>&1)"
if ! echo "${out}" | grep '^PATH=' >/dev/null; then
    fail "inherited AGENC_ variables are unset (command did not run: ${out})"
elif echo "${out}" | grep '^AGENC_' >/dev/null; then
    fail "inherited AGENC_ variables are unset"
else
    pass "inherited AGENC_ variables are unset"
fi

# 2. rex is hidden, the other tool in the same directory is not.
out="$(run_wrapper "${fixture_dirpath}/l2" /bin/sh -c 'command -v rex; command -v faketool' 2>&1)"
if echo "${out}" | grep 'rex' >/dev/null || ! echo "${out}" | grep 'faketool' >/dev/null; then
    fail "rex hidden from PATH (got: ${out})"
else
    pass "rex hidden from PATH"
fi
if echo "${out}" | grep 'faketool' >/dev/null; then
    pass "sibling tool still on PATH"
else
    fail "sibling tool still on PATH (got: ${out})"
fi

# 3. AGENC_E2E_REX_LIVE=1 keeps rex.
out="$(AGENC_E2E_REX_LIVE=1 run_wrapper "${fixture_dirpath}/l3" /bin/sh -c 'command -v rex' 2>&1)"
if echo "${out}" | grep 'rex' >/dev/null; then
    pass "AGENC_E2E_REX_LIVE=1 keeps rex"
else
    fail "AGENC_E2E_REX_LIVE=1 keeps rex (got: ${out})"
fi

# 4. A second wrapper refuses while the first holds the lock.
lock4="${fixture_dirpath}/l4"
run_wrapper "${lock4}" sleep 5 &
bg_pid=$!
waited=0
while [ ! -f "${lock4}/pid" ] && [ "${waited}" -lt 100 ]; do
    sleep 0.1
    waited=$((waited + 1))
done
out="$(run_wrapper "${lock4}" true 2>&1)"
rc=$?
expected="another make e2e is already running in this checkout (pid "
if [ "${rc}" -eq 1 ] && echo "${out}" | grep -F "${expected}" >/dev/null \
    && echo "${out}" | grep -F "); wait for it or stop it" >/dev/null; then
    pass "second wrapper refuses while lock is held"
else
    fail "second wrapper refuses while lock is held (rc=${rc}, out: ${out})"
fi
kill "${bg_pid}" 2>/dev/null || true
wait "${bg_pid}" 2>/dev/null || true
bg_pid=""

# 5. A lock left by a dead PID is taken over.
lock5="${fixture_dirpath}/l5"
mkdir -p "${lock5}"
sleep 0 &
dead_pid=$!
wait "${dead_pid}" 2>/dev/null
echo "${dead_pid}" > "${lock5}/pid"
out="$(run_wrapper "${lock5}" echo ran 2>&1)"
rc=$?
if [ "${rc}" -eq 0 ] && [ "${out}" = "ran" ]; then
    pass "stale lock is taken over"
else
    fail "stale lock is taken over (rc=${rc}, out: ${out})"
fi

# 6. The command's exit status passes through, and the lock is released.
run_wrapper "${fixture_dirpath}/l6" /bin/sh -c 'exit 7' >/dev/null 2>&1
rc=$?
if [ "${rc}" -eq 7 ]; then
    pass "exit status passes through"
else
    fail "exit status passes through (rc=${rc})"
fi
if [ -e "${fixture_dirpath}/l6" ]; then
    fail "lock released on exit"
else
    pass "lock released on exit"
fi

if [ "${failures}" -gt 0 ]; then
    echo "${failures} check(s) failed"
    exit 1
fi
echo "All e2e-env checks passed"
