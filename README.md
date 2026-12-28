<div align="center">

# run(ECS)

**Manage AWS ECS with simple commands.**

An open-source CLI for managing tasks and services across your ECS clusters.

[runecs.org](https://runecs.org)

[![GitHub release (**latest** by date)](https://img.shields.io/github/v/release/meap/runecs?logo=GitHub)](https://github.com/meap/runecs/releases)
[![GitHub all releases](https://img.shields.io/github/downloads/meap/runecs/total?label=all%20time%20downloads)](https://github.com/meap/runecs/releases/)
[![Docker Pulls](https://img.shields.io/docker/pulls/preichl/runecs?logo=docker)](https://hub.docker.com/r/preichl/runecs)

</div>

```console
$ runecs run "bin/rails db:migrate" -w --service staging/web
== 20261214091200 AddIndexToUsers: migrating ==================
-- add_index(:users, :email, {unique: true})
   -> 0.0124s
== 20261214091200 AddIndexToUsers: migrated (0.0124s) =========
```

## Installation

RunECS is a cross-platform tool available for macOS, Linux, and Windows.

```bash
# Install via Homebrew (macOS/Linux)
brew install meap/runecs/runecs

# Or install with cURL (macOS/Linux)
curl -fsSL https://runecs.org/install.sh | sh

# Or install from source
go install github.com/meap/runecs@latest
```

The cURL script verifies the release checksum and installs the latest version to `~/.local/bin`. Run it again to update. Set `RUNECS_INSTALL_DIR` to install elsewhere:

```bash
curl -fsSL https://runecs.org/install.sh | RUNECS_INSTALL_DIR="$HOME/bin" sh
```

Pre-compiled binaries for all platforms are available on our [releases page](https://github.com/meap/runecs/releases).

When a newer version is available, RunECS prints a notice after the command finishes. It checks GitHub only when running in a terminal and the `CI` environment variable is not set. Docker does not pass `CI` into the container, so add `-e CI` when you use `docker run -t` in a pipeline.

### Docker

You can also use RunECS as a Docker image for containerized execution:

```bash
docker run \
  -e AWS_ACCESS_KEY_ID=$AWS_ACCESS_KEY_ID \
  -e AWS_SECRET_ACCESS_KEY=$AWS_SECRET_ACCESS_KEY \
  -e AWS_REGION=$AWS_REGION \
  preichl/runecs list
```

## Configuration

RunECS uses your AWS credentials from environment variables or a profile selected with `--profile`. See [AWS Authentication](docs/aws-authentication.md) for details.

Commands that target a service take it as `--service cluster/service`, for example `--service staging/web`.

## Commands

Run `runecs --help` to see all available commands.

### Run a task

Run a one-off command, such as a database migration, with the same network access, environment variables, and IAM permissions as the service:

```bash
runecs run "bin/rails db:migrate" -w --service staging/web
```

With `-w`, RunECS streams the task output and waits for it to finish. Both AWS Fargate and EC2 capacity providers are supported; the launch type is selected from the service configuration.

Override task resources with `--cpu` and `--memory` without modifying the task definition:

```bash
runecs run "bin/rails db:migrate" -w --cpu 1024 --memory 4GB --service staging/web
```

`--cpu` (`-c`) accepts CPU units (e.g., 256, 512, 1024). `--memory` (`-m`) accepts MiB (e.g., 512, 1024) or a GB suffix (e.g., 1GB, 2GB).

### Stream logs

Stream CloudWatch logs from the service with `-f`, or leave it out to see the last hour:

```bash
runecs logs -f --service staging/web
```

### List services

List services across all clusters in the current AWS region. Add `--all` to include running tasks:

```bash
runecs list
```

### Deploy an image

Create a new task definition revision from a Docker tag or commit SHA and update the service. Use it to ship a specific build or roll back to a known-good version:

```bash
runecs deploy -i v2.4.0 --service staging/web
```

### Scale a service

Set the desired task count without changing the task definition:

```bash
runecs scale 5 --service staging/web
```

### Restart services

Perform a rolling restart of a service, and wait until the new tasks are running:

```bash
runecs restart --wait --service staging/web
```

Use `--cluster` instead of `--service` to restart every service in a cluster:

```bash
runecs restart --cluster staging
```

- `--wait` exits with a non-zero status if the deployment fails, is rolled back by the circuit breaker, or does not finish within 30 minutes. With `--cluster`, all services are restarted first and then awaited together.
- `--kill` terminates all running tasks at once instead of a rolling restart; ECS then starts replacements. It cannot be combined with `--wait`: RunECS prints a warning and does not wait.
- With `--cluster`, services are restarted sequentially. A failure in one service does not stop the others; failed services are reported and the command exits with a non-zero status.

### View revisions

Check which images your active task definitions reference. Use `--last` to limit the list:

```bash
runecs revisions --last 3 --service staging/web
```

### Prune revisions

Deregister old task definitions. Preview the cleanup with `--dry-run` first:

```bash
runecs prune --dry-run --keep-last 2 --service staging/web
```

`--keep-last` keeps the most recent N definitions (default 50). `--keep-days` also keeps definitions newer than N days.

## FAQ

#### How does this differ from AWS CLI?

AWS CLI covers the entire ECS API, so everyday tasks often take several calls and long parameters. RunECS covers only the common workflows, each with a single command.
