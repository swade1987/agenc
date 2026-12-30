#!/usr/bin/env bash
# Re-runs the jobs of one GitHub Actions run that GitHub never started because it
# had no runner free, and waits for the result, until they have run or the run
# reaches the cap. .github/workflows/rerun-unstarted-jobs.yml calls it.
#
# A job that ran and failed is never re-run: that would hide a real failure.
# Neither is one cancelled because a newer push replaced it. That one may never
# have had a runner either, so what tells them apart is the note GitHub leaves
# on the job, not the missing runner.
#
# Usage: rerun-unstarted-jobs.sh <run-id>
# Needs gh and jq. Environment:
#   GITHUB_REPOSITORY  owner/repo (GitHub sets it)
#   GH_TOKEN           needs actions: write and checks: read
#   MAX_ATTEMPTS       stop when the run has had this many attempts, first included
#   POLL_SECONDS       time between looks at a run that is still going
set -euo pipefail

readonly NO_RUNNER_NOTE="The job was not acquired by Runner of type hosted"

run_id="${1:?usage: rerun-unstarted-jobs.sh <run-id>}"
repo="${GITHUB_REPOSITORY:?set GITHUB_REPOSITORY to owner/repo}"
# In the runs this was written from, the unluckiest job got a runner on attempt 7.
max_attempts="${MAX_ATTEMPTS:-8}"
poll_seconds="${POLL_SECONDS:-60}"

say() {
    echo "$1"
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "- $1" >> "${GITHUB_STEP_SUMMARY}"; fi
}

# Reads from the API. One failed read must not end a wait that can last hours.
# gh prints the body of an error response too, so only a good try's is passed on.
read_api() {
    local try body
    for try in 1 2 3 4 5; do
        if body="$(gh api "repos/${repo}/$1")"; then
            printf '%s\n' "${body}"
            return 0
        fi
        echo "Reading $1 failed (try ${try} of 5)" >&2
        sleep "${poll_seconds}"
    done
    return 1
}

# Prints the ids of the jobs in $1 (a jobs response) that no runner ever took.
unstarted_jobs() {
    local id notes
    for id in $(jq -r '.jobs[] | select(.conclusion == "cancelled" and (.runner_id // 0) == 0) | .id' <<< "$1"); do
        notes="$(read_api "check-runs/${id}/annotations")" || return 1
        if jq -e --arg note "${NO_RUNNER_NOTE}" 'any(.[]; .message | startswith($note))' <<< "${notes}" >/dev/null; then
            echo "${id}"
        fi
    done
}

# Whether a newer push to the same pull request has its own run of this workflow.
# Both share a concurrency group, so re-running this one would cancel that one.
# A newer run that was itself cancelled has no result to protect. On main every
# commit has its own group, so nothing there is superseded.
is_superseded() {
    local newer branch
    if [ "$(jq -r '.event' <<< "$1")" != "pull_request" ]; then return 1; fi
    branch="$(jq -r '.head_branch | @uri' <<< "$1")"
    newer="$(read_api "actions/workflows/$(jq -r '.workflow_id' <<< "$1")/runs?event=pull_request&per_page=20&branch=${branch}")" || exit 1
    jq -e --argjson run "$1" 'any(.workflow_runs[];
        .run_number > $run.run_number and .conclusion != "cancelled" and .head_repository.id == $run.head_repository.id)' <<< "${newer}" >/dev/null
}

previous_attempt=0
refusals=0
while true; do
    run="$(read_api "actions/runs/${run_id}")"
    attempt="$(jq -r '.run_attempt' <<< "${run}")"
    # Right after a re-run is accepted, GitHub can still report the old attempt.
    if [ "$(jq -r '.status' <<< "${run}")" != "completed" ] || [ "${attempt}" -le "${previous_attempt}" ]; then
        sleep "${poll_seconds}"
        continue
    fi

    jobs="$(read_api "actions/runs/${run_id}/jobs?per_page=100")"
    unstarted="$(unstarted_jobs "${jobs}")"
    if [ -z "${unstarted}" ]; then
        say "Attempt ${attempt} of run ${run_id} ended as $(jq -r '.conclusion' <<< "${run}"), with no job left that GitHub never started."
        exit 0
    fi
    names="$(jq -r --arg ids "${unstarted}" '($ids | split("\n")) as $ids
        | [.jobs[] | select((.id | tostring) | IN($ids[])) | .name] | join(", ")' <<< "${jobs}")"

    # GitHub ends a run with a lost job as a failure. Cancelled means someone, or a
    # newer run, stopped it while its other jobs were going.
    if [ "$(jq -r '.conclusion' <<< "${run}")" = "cancelled" ]; then
        say "GitHub never started ${names} in run ${run_id}, but the run was then cancelled, so it is left alone."
        exit 0
    fi
    if is_superseded "${run}"; then
        say "GitHub never started ${names} in run ${run_id}, but a newer push has replaced that run, so it is left alone."
        exit 0
    fi
    if [ "${attempt}" -ge "${max_attempts}" ]; then
        echo "::warning::GitHub never started ${names} in run ${run_id}, in ${attempt} attempts. Re-run it by hand."
        say "Gave up on ${names} in run ${run_id}: the cap is ${max_attempts} attempts."
        exit 0
    fi

    # GitHub's "re-run failed jobs" also re-runs jobs that really failed. Beside
    # one of those, re-run a single unstarted job; the next round takes the next.
    unsuccessful="$(jq '[.jobs[] | select(.conclusion | IN("success", "skipped", "neutral") | not)] | length' <<< "${jobs}")"
    if [ "${unsuccessful}" -eq "$(wc -l <<< "${unstarted}")" ]; then
        rerun="actions/runs/${run_id}/rerun-failed-jobs"
    else
        rerun="actions/jobs/$(head -n 1 <<< "${unstarted}")/rerun"
    fi
    # A refused request changes nothing, so look at the run again and ask again.
    if ! gh api --method POST "repos/${repo}/${rerun}" >/dev/null; then
        refusals=$((refusals + 1))
        if [ "${refusals}" -ge 5 ]; then
            echo "::error::GitHub refused ${refusals} requests to re-run ${names} in run ${run_id}."
            exit 1
        fi
        sleep "${poll_seconds}"
        continue
    fi
    say "GitHub never started ${names} in attempt ${attempt} of run ${run_id}. Asked for a re-run (${rerun})."
    previous_attempt="${attempt}"
    sleep "${poll_seconds}"
done
