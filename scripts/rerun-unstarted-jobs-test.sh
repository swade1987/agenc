#!/usr/bin/env bash
# Tests scripts/rerun-unstarted-jobs.sh on runs of this repository's CI and E2E
# workflows, recorded from GitHub's API into scripts/testdata/unstarted-jobs/
# with only the fields the script or this test reads. A stand-in `gh` plays a
# recording back: each re-run moves on to the next attempt GitHub recorded.
# Needs jq, but no network. Runs under macOS's bash 3.2 as well as Linux bash.
set -u

script_dirpath="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
data_dirpath="${script_dirpath}/testdata/unstarted-jobs"

command -v jq >/dev/null || { echo "FAIL: jq is required on PATH"; exit 1; }

fixture_dirpath="$(mktemp -d)"
cleanup() {
    # Only the fixture this run created.
    rm -rf "${fixture_dirpath}"
}
trap cleanup EXIT

failures=0
pass() { echo "PASS: $1"; }
fail() { echo "FAIL: $1"; failures=$((failures + 1)); }

mkdir -p "${fixture_dirpath}/bin"
cat > "${fixture_dirpath}/bin/gh" <<'GH'
#!/usr/bin/env bash
# Stand-in for `gh api`. An unknown request fails, so the script cannot pass by
# asking for something GitHub was never seen to answer.
set -eu
# A script that waits for something no recording holds must fail, not hang.
echo x >> "${FAKE_GH_DIR}/requests"
[ "$(wc -l < "${FAKE_GH_DIR}/requests")" -le 100 ] || { echo "over 100 requests" >&2; exit 1; }
attempt="$(cat "${FAKE_GH_DIR}/attempt")"
now=".attempts[$((attempt - 1))]"
if [ "$2" = "--method" ]; then
    echo "$4" >> "${FAKE_GH_DIR}/reruns"
    if [ -e "${FAKE_GH_DIR}/refuse" ]; then
        rm "${FAKE_GH_DIR}/refuse"
        exit 1
    fi
    echo $((attempt + 1)) > "${FAKE_GH_DIR}/attempt"
    exit 0
fi
if [ -e "${FAKE_GH_DIR}/break-read" ]; then
    rm "${FAKE_GH_DIR}/break-read"
    echo "<html>502 Bad Gateway</html>"
    exit 1
fi
path="${2#repos/owner/repo/}"
case "${path}" in
    actions/runs/*/jobs\?*) jq -e "${now}.jobs" "${RECORDING}" ;;
    actions/runs/*) jq -e "${now}.run" "${RECORDING}" ;;
    check-runs/*/annotations)
        id="${path#check-runs/}"
        jq -e --arg id "${id%/annotations}" "${now}.annotations[\$id]" "${RECORDING}" ;;
    # Only the runs that existed at AS_OF, by default when this attempt ended.
    actions/workflows/*/runs\?*)
        jq -e --arg as_of "${AS_OF:-}" "(if \$as_of == \"\" then ${now}.run.updated_at else \$as_of end) as \$t | .branch_runs | .workflow_runs |= map(select(.created_at <= \$t))" "${RECORDING}" ;;
    *) echo "unexpected request: $*" >&2; exit 1 ;;
esac
GH
chmod +x "${fixture_dirpath}/bin/gh"

# replay <recording file> <first attempt> [VAR=value...]: sets out, rc, reruns
replay() {
    local recording="$1" first="$2"
    shift 2
    echo "${first}" > "${fixture_dirpath}/attempt"
    : > "${fixture_dirpath}/reruns"
    : > "${fixture_dirpath}/requests"
    out="$(env -u GITHUB_STEP_SUMMARY -u MAX_ATTEMPTS -u AS_OF PATH="${fixture_dirpath}/bin:${PATH}" \
        GITHUB_REPOSITORY=owner/repo POLL_SECONDS=0 FAKE_GH_DIR="${fixture_dirpath}" RECORDING="${recording}" "$@" \
        "${script_dirpath}/rerun-unstarted-jobs.sh" "$(jq -r '.attempts[0].run.id' "${recording}")" 2>&1)"
    rc=$?
    reruns="$(sed 's|^repos/owner/repo/actions/||' "${fixture_dirpath}/reruns")"
}

# expect <name> <expected reruns, one per line> <text the output must hold>
expect() {
    if [ "${rc}" -eq 0 ] && [ "${reruns}" = "$2" ] && grep -F "$3" <<< "${out}" >/dev/null; then
        pass "$1"
    else
        fail "$1 (rc=${rc}, re-runs: ${reruns:-none}): ${out}"
    fi
}

# times <n> <line>: the line n times
times() { for _ in $(seq "$1"); do echo "$2"; done; }

replay "${data_dirpath}/lost-twice-then-ran.json" 1
expect "(a) jobs no runner took are re-run until they run" \
    "$(times 2 runs/51433650557/rerun-failed-jobs)" "ended as success"

replay "${data_dirpath}/lost-five-times-then-ran.json" 1
expect "(b) the default cap leaves room for five lost attempts in a row" \
    "$(times 5 runs/51160699661/rerun-failed-jobs)" "ended as success"

replay "${data_dirpath}/lost-five-times-then-ran.json" 1 MAX_ATTEMPTS=3
expect "(c) it stops at the cap" \
    "$(times 2 runs/51160699661/rerun-failed-jobs)" "the cap is 3 attempts"

replay "${data_dirpath}/real-failure.json" 1
expect "(d) a job that ran and failed is left alone" "" "ended as failure"

replay "${data_dirpath}/real-failure-beside-success.json" 1
expect "(e) a job that ran and failed beside one that passed is left alone" "" "ended as failure"

# Never started either, but because a newer push replaced the run.
replay "${data_dirpath}/replaced-by-newer-push.json" 1
expect "(f) a job cancelled for a newer push is left alone" "" "ended as cancelled"

# The next push came half an hour later, while a re-run could still be waiting.
replay "${data_dirpath}/lost-before-newer-push.json" 1 AS_OF=2026-12-28T05:30:00Z
expect "(g) a lost job is left alone when a newer push has its own run" "" "a newer push has replaced that run"

# No recorded run lost one job and really failed another, so this joins two: the
# lost job from main and the failed one from (e). The next attempt is a success.
jq -n --slurpfile lost "${data_dirpath}/main-one-job-lost.json" \
    --slurpfile failed "${data_dirpath}/real-failure-beside-success.json" \
    --slurpfile ran "${data_dirpath}/lost-twice-then-ran.json" '
    $lost[0]
    | .attempts[0].jobs.jobs |= (map(select(.conclusion == "cancelled")) + ($failed[0].attempts[0].jobs.jobs | map(select(.conclusion == "failure"))))
    | .attempts[0].annotations += $failed[0].attempts[0].annotations
    | .attempts += [$ran[0].attempts[2]]' > "${fixture_dirpath}/mixed.json"
replay "${fixture_dirpath}/mixed.json" 1
if [ "$(jq '.attempts[0].jobs.jobs | length' "${fixture_dirpath}/mixed.json")" != 2 ]; then
    fail "(h) the joined recording holds two jobs"
fi
expect "(h) beside a real failure, only the lost job is re-run" "jobs/161633936963/rerun" "GitHub never started make rex-smoke"

touch "${fixture_dirpath}/refuse"
replay "${data_dirpath}/lost-twice-then-ran.json" 1
expect "(i) a refused request is made again" \
    "$(times 3 runs/51433650557/rerun-failed-jobs)" "ended as success"

# Two runs for the same push cancelled each other, and the newer ended cancelled.
# GitHub recorded no attempt after the lost one, so a success stands in for it.
jq --slurpfile ran "${data_dirpath}/lost-twice-then-ran.json" \
    '.attempts += [$ran[0].attempts[2] | .run.run_attempt = 5]' "${data_dirpath}/lost-beside-cancelled-run.json" > "${fixture_dirpath}/beside-cancelled.json"
replay "${fixture_dirpath}/beside-cancelled.json" 4
expect "(j) a newer run that was cancelled does not stop the re-run" "runs/51404378736/rerun-failed-jobs" "ended as success"

touch "${fixture_dirpath}/break-read"
replay "${data_dirpath}/lost-twice-then-ran.json" 1
expect "(k) a failed read is tried again, without the error page it printed" \
    "$(times 2 runs/51433650557/rerun-failed-jobs)" "ended as success"

# Not recorded: main's run with a lost job, as if a person had cancelled it.
jq '.attempts[0].run.conclusion = "cancelled"' "${data_dirpath}/main-one-job-lost.json" > "${fixture_dirpath}/stopped.json"
replay "${fixture_dirpath}/stopped.json" 1
expect "(l) a run that was cancelled on purpose is not started again" "" "the run was then cancelled"

if [ "${failures}" -ne 0 ]; then
    echo "${failures} check(s) failed"
    exit 1
fi
echo "All rerun-unstarted-jobs checks passed"
