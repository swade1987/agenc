Rex smoke test against a private Rex server
===========================================

Issue: swade1987/agenc#11. Steve approved continuing the M5 roadmap unattended on 2026-12-14; the approach is my call, recorded here for him to check.

Why
---

`scripts/rex-smoke.sh` is the only end-to-end check of the Rex backend. It runs against whatever Rex server the developer has running (`scripts/rex-smoke.sh:6-19`): their own, live server, with their sessions on it. So it is run rarely, by hand, and its result depends on that server's environment. Measured on 2026-12-15:

- Rex accepts a private server: `rex server run --state-dir D/state --restore=false --config D/init.lua`, with `REX_RUNTIME_DIR=D/run`, listens on `D/run/server.sock`. A client with `REX_SERVER=unix://D/run/server.sock` reached it: `rex whoami` reported that server's PID and endpoint, and its session list started empty.
- `--listen` with a different socket breaks commands run inside blocks: Rex sets `REX_SERVER` in a block to `<REX_RUNTIME_DIR>/server.sock`, so the block's CLI looked for a server that was not there.
- A block's environment is the user's login shell environment plus the Rex server's own `PATH` appended, not the calling client's. A block's `PATH` showed the login `PATH` followed by the server's; a directory put first on the calling client's `PATH` did not appear.
- So which `claude` a mission's wrapper finds depends on the developer's shell profile. On a Mac whose profile puts `~/.local/bin` (real `claude`) on the login `PATH`, the smoke's stand-in `claude` (section 7b) never runs and three checks fail. With `ZDOTDIR` pointed at an empty directory, zsh reads no user startup files and the login `PATH` is the system default.
- A Rex server started from inside an AgenC mission passes `AGENC_MISSION_UUID` to every block; `mission new` then took itself for a child mission and put its window in the pool (#29). With no `AGENC_*` variable in the Rex server's environment, it did not.
- Against such a private server, main at 0ef1f40 passed 140 checks and failed only those three.
- Rex installs on macOS with `brew install --cask rex-app` (homebrew/cask, version 1.0.0,2275 installed here).

Approaches
----------

1. **A private-server runner script plus a make target (chosen).** `scripts/rex-private-smoke.sh` starts a throwaway Rex server in a temporary directory with a controlled environment, runs `scripts/rex-smoke.sh` against it, and stops it. `make rex-smoke` runs it. Nothing touches the developer's Rex server.
2. Teach `rex-smoke.sh` itself to start a server. Rejected: the script's rule is that it never starts Rex (every call passes `--autostart=false`), which is what keeps a mistake from starting one on the live socket; a separate runner keeps that rule intact.
3. A Go test harness. Rejected for now: the smoke script already holds 143 checks; reusing it costs nothing.

Design
------

- `scripts/rex-private-smoke.sh` (bash, macOS bash 3.2):
  - Refuses unless `rex` is on PATH, and refuses if `REX_SERVER` is set by the caller to anything other than its own socket (so it never inherits a live server address).
  - Creates `mktemp -d` work dir `W` with `run/`, `home/`, `state/`, an empty `zdot/`, an empty `init.lua`, and `bin/claude`: the stand-in `claude`.
  - The stand-in is moved out of `rex-smoke.sh` into `scripts/testdata/rex-standin-claude` (executable), and `rex-smoke.sh` section 7b copies it from there, so there is one copy.
  - Starts `rex server run --state-dir W/state --restore=false --config W/init.lua` in the background with an environment built from the caller's minus every `AGENC_*`, `TMUX`, `TMUX_PANE`, `REX_BLOCK` and `REX_SERVER`, plus `ZDOTDIR=W/zdot`, `REX_RUNTIME_DIR=W/run`, `REX_HOME=W/home`, `REX_CONFIG=W/init.lua`, and `PATH=W/bin:<caller PATH>`.
  - Waits up to 10 s for `rex --autostart=false whoami --json` (with `REX_SERVER=unix://W/run/server.sock`) to report the PID it started; otherwise fails, printing the server log.
  - Runs `scripts/rex-smoke.sh` with the same sanitised environment plus `REX_SERVER`, `REX_RUNTIME_DIR` and `REX_HOME`, and exits with its status.
  - A trap stops the server (SIGTERM to the PID it started, then wait) and removes `W` on exit, INT and TERM.
- `Makefile`: `rex-smoke: bin` runs `scripts/rex-private-smoke.sh`, then `$(MAKE) test-env-clean`, preserving the smoke's exit status.
- `scripts/rex-smoke.sh` header: say that `make rex-smoke` is the normal way to run it, against a private server; running it directly still uses whatever server `REX_SERVER` (or Rex's default) names.
- Docs: `CLAUDE.md` (Tmux integration / testing section) gets a short paragraph naming `make rex-smoke`; `docs/rex.md` if it mentions the smoke test.

Non-goals: a CI job (CI would need the Rex cask on a macOS runner; worth a follow-up once the local target is proven), fixing #29's fallback, and #32.

Acceptance
----------

`make rex-smoke` on this Mac passes every check, and `rex ls` against the developer's default server is not called at any point (the runner never unsets `--autostart=false` and never reads the default socket).
