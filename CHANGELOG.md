# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### New
- macOS and Linux users can now install runecs without Homebrew: `curl -fsSL https://runecs.org/install.sh | sh`. The script verifies the release checksum and installs to `~/.local/bin`, or to `RUNECS_INSTALL_DIR` if set. Run it again to update.
- `run --wait` now prints the task's logs while the task is running, instead of only after it finishes.
- runecs now tells you when a newer version is available. The notice is printed to stderr after the command finishes, and only in a terminal. It is turned off when the `CI` environment variable is set.
- `logs` now shows a short task ID in every entry, so the output of different tasks can be told apart. **This changes the output format:** the ID is a new column between the time and the message (`2026-12-14 12:08:17 3f9a1c72 message`), so scripts that parse the output need an update.
- `logs -f` now prints a warning to stderr when the service logs more than 500 entries per second. AWS then sends only a sample, which previously went unnoticed.

### Fixed
- `logs` without `-f` now includes tasks that have already stopped, so it shows why a crashing service failed. It also no longer leaves out tasks of services running more than 100 of them. As with `-f`, one-off tasks started with `runecs run` are included.
- `logs` now reads the log configuration from the task definition revision the service runs, not from the newest registered one. Previously it looked in the wrong place when a newer revision that was not deployed changed the log group, stream prefix or container name.
- `run --wait` no longer fails after a successful task when its task definition has no CloudWatch logging configured. It prints a warning and exits according to the task's exit code.
- `run --wait` now finds the logs of EC2 tasks that use the `awslogs` driver without `awslogs-stream-prefix`.
- `logs` no longer cuts off the output of services that logged more in the last hour than CloudWatch returns in one page.
- `logs` now fails with the underlying error when CloudWatch logs cannot be read completely (e.g. missing permissions or throttling). Entries printed before the failure stay on screen and the error says that the output is incomplete. Previously it ignored the error and could report that no logs were found.
- `logs -f` now fails with the reason when the log stream ends unexpectedly (e.g. the connection drops or AWS closes the session after three hours). Previously it exited with status 0. Stopping it with Ctrl+C still exits with status 0.
- `logs` and `run --wait` now print log entries to stdout instead of stderr, so they can be piped and redirected. Status messages go to stderr. If an entry cannot be written (e.g. the disk is full), the command fails; `run --wait` still waits for the task to finish first.
- `runecs version` in the Docker image now prints the release version instead of "No version provided".
- `runecs version` now prints the release version when runecs was installed with `go install`, instead of "No version provided".

## [0.11.2] - 2026-11-19

### Fixed
- `run --wait` no longer fails when ECS does not yet return a task it has just started. ECS is eventually consistent, so `DescribeTasks` can briefly report the new task as missing; runecs now re-checks the same task with a growing delay (1 s up to 5 s) for up to 2 minutes before giving up. Previously it stopped waiting at once, while the task kept running.

## [0.11.1] - 2026-11-19

### Fixed
- `run --wait` now prints the task's logs when the task exits with a non-zero code. Previously the output was dropped and only the exit code was reported, so a failed command (e.g. a database migration in CI) could not be diagnosed. runecs still exits with status 1.
- macOS no longer blocks `runecs` installed via Homebrew with "Apple could not verify “runecs” is free of malware". The Homebrew cask now removes the quarantine flag after install.

## [0.11.0] - 2026-11-19

### New
- `restart` now accepts `--wait` (`-w`) to block until the new deployment of the service (or of every service with `--cluster`) has completed. Fails on rollout failure or circuit-breaker rollback, and times out after 30 minutes. Not supported with `--kill` (a warning is printed and the command does not wait).

### Fixed
- `go install github.com/meap/runecs@latest` now works. The Go module path changed from `runecs.io/v1` to `github.com/meap/runecs`. Releases before this one cannot be installed with `go install`; use the release binaries or Homebrew for those.

## [0.10.0] - 2026-04-19

### New
- `run` now accepts `--cpu` and `--memory` flags to override task sizing on a per-run basis without editing the task definition.

### Fixed
- `run` no longer returns truncated logs. Previously Live Tail could miss events emitted before the tail attached or still in flight when the task stopped; now runecs waits for the task to finish, gives CloudWatch a moment to flush, and fetches the complete log.
- Error messages from AWS/ECS calls now include context so failures are easier to diagnose.

### Docs
- Added `AWS_REGION` guidance for profiles that don't set a region.
- Expanded direnv examples for AWS authentication setups.

### Under the hood
- Added a `make lint` target.
- Internal cleanup of prune defaults.

[0.11.2]: https://github.com/meap/runecs/compare/v0.11.1...v0.11.2
[0.11.1]: https://github.com/meap/runecs/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/meap/runecs/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/meap/runecs/compare/v0.9...v0.10.0
