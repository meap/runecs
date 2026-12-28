<div align="center">

# run(ECS)

<p align="center">Effortlessly run tasks and manage your services on AWS ECS.</p>

[![GitHub release (**latest** by date)](https://img.shields.io/github/v/release/meap/runecs?logo=GitHub)](https://github.com/meap/runecs/releases)
[![GitHub all releases](https://img.shields.io/github/downloads/meap/runecs/total?label=all%20time%20downloads)](https://github.com/meap/runecs/releases/)
[![Docker Pulls](https://img.shields.io/docker/pulls/preichl/runecs?logo=docker)](https://hub.docker.com/r/preichl/runecs)

</div>

<p>
    <img src="./images/demo.gif" width="100%" alt="RunECS - Simplified AWS ECS run task demonstration">
</p>

---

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

### AWS Credentials

RunECS supports multiple methods for AWS authentication. See [AWS Authentication](docs/aws-authentication.md) for detailed configuration options.

## Key Features

Run `runecs --help` to see all available commands. The examples below demonstrate common use cases.

### Deploy a Specific Docker Image Tag

Deploy a specific Docker image tag or commit SHA to an ECS service. Use this feature for rollbacks to known-good versions or deploying specific builds:

```bash
runecs deploy --service mycanvas-ecs-staging-cluster/web -i 9cd43549f03faf9bbc0ddc3eba8585f00098b240
```

### Run One-Off Commands in ECS

Execute one-off commands directly in the ECS environment. This makes database migrations, maintenance tasks, and debugging ideal within configured VPC and security groups. Commands execute with the same network access, environment variables, and IAM permissions as the services:

```bash
runecs run "echo \"HELLO WORLD\"" -w --service mycanvas-ecs-staging-cluster/web
```

**RunECS supports both AWS Fargate and EC2 capacity providers.** The tool automatically selects the appropriate launch type based on service configuration. When you use the `-w` flag, RunECS waits for task completion and streams full output to the terminal. This approach works well for interactive debugging and migration scripts.

#### CPU and Memory Overrides

One-off tasks often need different resources than the service defaults. A database migration might require more memory, while a lightweight health check needs far less CPU. Use the `--cpu` and `--memory` flags to override resource allocation per task without modifying the task definition:

```bash
# Run a memory-intensive migration with 4 GB of memory
runecs run "bin/rails db:migrate" -w --memory 4GB --service mycanvas-ecs-staging-cluster/web

# Run a CPU-intensive data export with 1024 CPU units
runecs run "bin/export" -w --cpu 1024 --service mycanvas-ecs-staging-cluster/web
```

The `--cpu` (`-c`) flag accepts CPU units as integers (e.g., 256, 512, 1024). The `--memory` (`-m`) flag accepts values in MiB (e.g., 512, 1024) or with a GB suffix (e.g., 1GB, 2GB).

### Scale ECS Services

Adjust the desired count of tasks for an ECS service instantly:

```bash
runecs scale 5 --service mycanvas-ecs-staging-cluster/web
```

This command directly modifies the service's desired count using `UpdateService`, providing immediate scaling without creating task sets or managing deployment configurations.

### View ECS Service Logs

Access CloudWatch logs for your ECS services with built-in streaming capabilities:

```bash
runecs logs --service mycanvas-ecs-staging-cluster/web
```

For real-time log monitoring, use the follow flag to stream logs as they are generated:

```bash
runecs logs -f --service mycanvas-ecs-staging-cluster/web
```

RunECS automatically discovers CloudWatch log groups and streams associated with your service. The tool fetches logs from all running tasks and displays them chronologically. Without the follow flag, it shows logs from the last hour. With follow mode, it provides real-time streaming until interrupted.

### Restart ECS Services

Restart ECS services gracefully without downtime, or force immediate task termination when required:

```bash
runecs restart --service mycanvas-ecs-staging-cluster/addrp
```

By default, RunECS performs a rolling restart. Tasks get replaced one by one to maintain service availability. For immediate task termination (such as clearing stuck processes or forcing configuration reloads), use the `--kill` flag to terminate all tasks at once. The service then spawns replacements according to the desired count.

To restart every service in a cluster at once, use the `--cluster` flag instead of `--service`:

```bash
runecs restart --cluster mycanvas-ecs-staging-cluster
```

Services are restarted sequentially, and the `--kill` flag applies to all of them. A failure in one service does not stop the others; the command reports failed services and exits with a non-zero status if any restart failed.

To block until the new tasks are running, add the `--wait` flag (works with both `--service` and `--cluster`):

```bash
runecs restart --wait --service mycanvas-ecs-staging-cluster/addrp
```

RunECS tracks the new deployment and exits once its rollout completes. It exits with a non-zero status if the deployment fails, is rolled back by the circuit breaker, or does not finish within 30 minutes. In cluster mode, all services are restarted first and then awaited together. Waiting is not supported with `--kill`; in that case RunECS prints a warning and does not wait.

## FAQ

#### How does this differ from AWS CLI?

While AWS CLI offers comprehensive control over ECS clusters, its extensive feature set can introduce significant complexity for everyday tasks. RunECS streamlines common ECS operations by focusing on the workflows developers use most frequently, providing an intuitive and efficient command-line experience without sacrificing functionality.
