---
name: verify
description: Check an AgenC change by running the real CLI and server in the isolated test environment, trying to break it, and reporting what it did. Use before committing or opening a pull request for a code change, and when asked to verify, test for real, try out or prove that a change works here.
---

Prove the change by using AgenC the way a person or an agent does. `make check` passing is not the answer to "does it work": the pre-commit hook runs it anyway, and it never starts the server.

Run it
------

Write the commands that exercise the change into a script outside the repository, and run it with:

```sh
make scenario SCRIPT=<path to your script>
```

That builds the binary, creates a new `_test-env/` (replacing any that is there), runs your script with `bash` from the repository root, and tears everything down. It exits non-zero when your script does, so without a failing check in the script the exit code says nothing: read the output. In the script:

```sh
./_build/agenc-test server start        # first: the on-demand start CLAUDE.md describes fails in a new test environment
./_build/agenc-test config sleep add --days mon --start 22:00 --end 06:00; echo "exit $?"
./_build/agenc-test config sleep ls
cat _test-env/server/server.log         # what the server did
```

**Use one script for the whole check, never `_build/agenc-test` straight from your shell.** You are probably inside an AgenC mission, whose shell carries `AGENC_*`, `TMUX` and Rex variables that point at the user's real sessions; `make scenario` removes them, as `make e2e` does. Never run `_build/agenc` here: it uses the user's own `~/.agenc`.

`mission new` starts a real Claude process. `make scenario` removes the login token that `make test-env` copies in, but Claude may find the user's login another way, so use `mission new` only when the change is about missions, and give it no prompt that does work.

What counts as verified
-----------------------

- **You saw the changed behaviour, not just exit 0.** Write down what the output must be before you run, then compare. An empty-state line such as "No active missions." proves nothing about a table: create the rows first.
- **You looked at the state behind it.** For anything that writes, read it back through another command, `_test-env/config/config.yml` or `sqlite3 _test-env/database.sqlite`, and again after `server stop` and `server start` if it should survive a restart.
- **You tried to break it.** Pick the inputs this change is likeliest to get wrong: a missing or unknown ID, a value out of range, an empty list, the same command twice, the server stopped, a hand-edited `config.yml`. An error must exit non-zero and say what to do.
- **You followed the output to where it is used.** If the change alters something people pass to another command (a number, an ID, a name), pass it on and check that the right thing happened.
- **Output for agents stays plain.** Pipe a changed command through `od -c` and look for `033`.

This does not replace the E2E test that CLAUDE.md requires for a change in behaviour; what you learn here is usually that test. CLAUDE.md's "Tmux integration" section lists what no script can reach, and `make rex-smoke` covers Rex.

Report the commands you ran, what each showed, anything wrong, and what you could not exercise. If something is wrong, fix it and run the check again before you say it works.

Why it is built this way: `design.md`, beside this file.
