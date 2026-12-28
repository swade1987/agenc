Purpose
=======

Gives a coding agent a safe way to run a changed AgenC and see it work, before the change reaches the E2E suite. Claude Code runs a project skill named `verify` before each commit, except for changes to docs or tests (https://code.claude.com/docs/en/skills, "Run your checks before each commit", read 2026-12-28).

Provenance
==========

- **2026-12-28**: created, with the `scenario` target in the `Makefile`.

Design decisions
================

- **One script through `scripts/e2e-env.sh`, not separate commands.** The wrapper hides `rex` by building a temporary `PATH` that it deletes when its command ends. A server started by one wrapped command would be left with a `PATH` that no longer exists, so the server and everything that talks to it have to live inside one run.
- **`make scenario` shares the lock with `make e2e`**, because both use the same `_test-env/`.
- **No login token.** `make test-env` copies the real installation's token, which a check does not need and a mission could spend. The `scenario` target deletes the copy before the script runs, and does not pass on a login held in the environment, where a mission has one.
