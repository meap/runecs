// Copyright (c) Petr Reichl and affiliates. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package ecs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/meap/runecs/internal/utils"
)

func describeTask(ctx context.Context, client *ecs.Client, taskArn *string) (TaskDefinition, error) {
	resp, err := client.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{TaskDefinition: taskArn})
	if err != nil {
		return TaskDefinition{}, fmt.Errorf("failed to describe task definition: %w", err)
	}

	logGroup, logStreamPrefix, containerName, err := getLogStreamPrefix(ctx, client, *taskArn)
	if err != nil {
		return TaskDefinition{}, err
	}

	output := TaskDefinition{}
	output.Name = containerName
	output.LogGroup = logGroup
	output.LogStreamPrefix = logStreamPrefix

	if resp.TaskDefinition.Cpu == nil {
		return TaskDefinition{}, fmt.Errorf("task definition has no CPU specification: %s", *taskArn)
	}
	if resp.TaskDefinition.Memory == nil {
		return TaskDefinition{}, fmt.Errorf("task definition has no memory specification: %s", *taskArn)
	}

	output.Cpu = *resp.TaskDefinition.Cpu
	output.Memory = *resp.TaskDefinition.Memory

	// Extract RequiresCompatibilities - required field
	if len(resp.TaskDefinition.RequiresCompatibilities) == 0 {
		return TaskDefinition{}, fmt.Errorf("task definition has no compatibility requirements: %s", *taskArn)
	}
	compatibilities := make([]string, len(resp.TaskDefinition.RequiresCompatibilities))
	for i, compat := range resp.TaskDefinition.RequiresCompatibilities {
		compatibilities[i] = string(compat)
	}
	output.RequiresCompatibilities = compatibilities

	return output, nil
}

func isMissing(failure types.Failure) bool {
	return aws.ToString(failure.Reason) == "MISSING"
}

func containerRuntimeID(containers []types.Container, containerName string) string {
	for _, container := range containers {
		if aws.ToString(container.Name) == containerName {
			return aws.ToString(container.RuntimeId)
		}
	}

	return ""
}

func checkTaskStatus(ctx context.Context, cluster string, client *ecs.Client, task, containerName string) (bool, string, error) {
	output, err := client.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: &cluster,
		Tasks:   []string{task},
	})

	if err != nil {
		return false, "", fmt.Errorf("failed to describe task: %w", err)
	}

	// The ECS API is eventually consistent: a task that RunTask just started
	// may be reported as MISSING for a short while.
	if slices.ContainsFunc(output.Failures, isMissing) {
		return false, "", errTaskNotVisible
	}

	taskInfo, err := utils.SafeGetFirstPtr(output.Tasks, "no tasks found in response")
	if err != nil {
		return false, "", fmt.Errorf("failed to get task information: %w", err)
	}

	runtimeID := containerRuntimeID(taskInfo.Containers, containerName)

	if taskInfo.LastStatus == nil {
		return false, runtimeID, errors.New("task has no status information")
	}

	if *taskInfo.LastStatus == "STOPPED" {
		container, err := utils.SafeGetFirstPtr(taskInfo.Containers, "no containers found in task")
		if err != nil {
			return false, runtimeID, fmt.Errorf("failed to get container information: %w", err)
		}

		if container.ExitCode == nil {
			return false, runtimeID, errors.New("stopped container has no exit code")
		}

		if taskInfo.TaskArn == nil {
			return false, runtimeID, errors.New("task has no ARN")
		}

		if exitCode := *container.ExitCode; exitCode != 0 {
			return true, runtimeID, fmt.Errorf("task %s failed with exit code %d", *taskInfo.TaskArn, exitCode)
		}
	}

	return *taskInfo.LastStatus == "STOPPED", runtimeID, nil
}

// logDeliveryGracePeriod is how long we wait after the task reaches STOPPED
// before fetching logs, giving CloudWatch Logs time to receive the final
// events from the stopped container.
const logDeliveryGracePeriod = 5 * time.Second

// taskStatusPollInterval is the cadence at which the task status is polled.
const taskStatusPollInterval = 5 * time.Second

// errTaskNotVisible means DescribeTasks does not return the task (yet).
var errTaskNotVisible = errors.New("task not found by DescribeTasks")

// taskVisibilityTimeout bounds how long a freshly started task may stay
// invisible to DescribeTasks. Retries back off from
// taskVisibilityInitialBackoff up to taskStatusPollInterval.
const (
	taskVisibilityTimeout        = 2 * time.Minute
	taskVisibilityInitialBackoff = 1 * time.Second
)

// WaitForTask polls until the ECS task reaches STOPPED and passes its log
// events to onLog as FilterLogEvents returns them. Live Tail is intentionally
// not used here: it would miss events emitted before the tail session is
// established and any in-flight events at the moment the task stops.
func WaitForTask(ctx context.Context, clients *AWSClients, cluster string, result *ExecuteResult, onLog func(LogEntry)) error {
	taskArn := result.TaskArn

	taskID, err := extractARNResource(taskArn)
	if err != nil {
		return fmt.Errorf("failed to extract task ID from ARN: %w", err)
	}

	// Capture a start time before polling so the post-completion log fetch
	// covers the full task lifetime even if its clock drifts slightly.
	startTimeMillis := time.Now().Add(-time.Minute).UnixMilli()

	logs := &taskLogFollower{
		client:       clients.CloudWatchLogs,
		logGroup:     result.LogGroup,
		startTime:    startTimeMillis,
		seenEventIDs: map[string]struct{}{},
		onLog:        onLog,
	}

	if result.LogStreamPrefix != "" {
		result.LogStreamName = fmt.Sprintf("%s/%s/%s", result.LogStreamPrefix, result.ContainerName, taskID)
	}

	fmt.Println("Waiting for task to complete... Press CTRL+C to stop waiting (task will continue running).")

	// A non-zero exit is returned only after the logs are fetched, so the
	// caller can show the output that explains the failure.
	var taskErr error

	// Until DescribeTasks first returns the task, re-check the same ARN with
	// a growing delay. A task that disappears after being seen is an error.
	seen := false
	visibilityDeadline := time.Now().Add(taskVisibilityTimeout)
	backoff := taskVisibilityInitialBackoff

	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled while waiting for task completion: %w", ctx.Err())
		default:
		}

		stopped, runtimeID, err := checkTaskStatus(ctx, cluster, clients.ECS, taskArn, result.ContainerName)
		delay := taskStatusPollInterval

		if result.LogStreamName == "" {
			result.LogStreamName = runtimeID
		}

		logs.logStreamName = result.LogStreamName
		canReadLogs := result.HasCloudWatchLogs() && result.LogStreamName != ""

		switch {
		case errors.Is(err, errTaskNotVisible) && !seen:
			if time.Now().After(visibilityDeadline) {
				return fmt.Errorf("task %s still not visible after %s: %w", taskArn, taskVisibilityTimeout, err)
			}

			delay = backoff
			backoff = min(backoff*2, taskStatusPollInterval)
		case err != nil && !stopped:
			return err
		default:
			seen = true
		}

		if stopped {
			taskErr = err
			result.Finished = true

			break
		}

		nextPoll := time.After(delay)

		if canReadLogs {
			readCtx, cancelRead := context.WithTimeout(ctx, delay)
			err = logs.emitRecent(readCtx)

			cancelRead()

			if err != nil {
				slog.Debug("failed to read task logs, retrying on the next poll", "error", err)
			}
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("context cancelled while waiting for task completion: %w", ctx.Err())
		case <-nextPoll:
		}
	}

	if !result.HasCloudWatchLogs() || result.LogStreamName == "" {
		return taskErr
	}

	// Grace period: CloudWatch Logs delivery lags container output by a few
	// seconds. Fetching immediately on STOPPED would race against the final
	// log batch and return an incomplete log.
	select {
	case <-ctx.Done():
		return fmt.Errorf("context cancelled while waiting for log delivery: %w", ctx.Err())
	case <-time.After(logDeliveryGracePeriod):
	}

	err = logs.emitRemaining(ctx)
	if err != nil {
		return errors.Join(taskErr, fmt.Errorf("failed to fetch task logs: %w", err))
	}

	return taskErr
}

func Execute(ctx context.Context, clients *AWSClients, cluster, service string, cmd []string, dockerImageTag string, cpuOverride, memoryOverride string) (*ExecuteResult, error) {
	// Describe the service to get its configuration
	resp, err := clients.ECS.DescribeServices(ctx, &ecs.DescribeServicesInput{
		Cluster:  &cluster,
		Services: []string{service},
	})
	if err != nil {
		return nil, fmt.Errorf("error describing service %s in cluster %s: %w", service, cluster, err)
	}

	serviceInfo, err := utils.SafeGetFirstPtr(resp.Services, "no services found in response")
	if err != nil {
		return nil, fmt.Errorf("failed to get service information: %w", err)
	}

	// Fetch the latest task definition
	latestTaskDefArn, err := latestTaskDefinitionArn(ctx, cluster, service, clients.ECS)
	if err != nil {
		return nil, fmt.Errorf("error getting task definition for service %s: %w", service, err)
	}

	// Extract network configuration if available
	taskDefArn := latestTaskDefArn

	var subnets []string

	var securityGroups []string

	if serviceInfo.NetworkConfiguration != nil && serviceInfo.NetworkConfiguration.AwsvpcConfiguration != nil {
		subnets = serviceInfo.NetworkConfiguration.AwsvpcConfiguration.Subnets
		securityGroups = serviceInfo.NetworkConfiguration.AwsvpcConfiguration.SecurityGroups
	}

	// Extract capacity provider strategy if available
	var capacityProviderStrategy []types.CapacityProviderStrategyItem
	if len(serviceInfo.CapacityProviderStrategy) > 0 {
		capacityProviderStrategy = serviceInfo.CapacityProviderStrategy
	}

	tdef, err := describeTask(ctx, clients.ECS, &taskDefArn)
	if err != nil {
		return nil, fmt.Errorf("error loading task definition %s: %w", taskDefArn, err)
	}

	var taskDef string

	newTaskDefCreated := false

	if dockerImageTag != "" {
		taskDef, err = cloneTaskDef(ctx, cluster, service, dockerImageTag, clients.ECS)
		if err != nil {
			return nil, err
		}
		newTaskDefCreated = true
	} else {
		taskDef = taskDefArn
	}

	containerOverride := types.ContainerOverride{
		Name:    &tdef.Name,
		Command: cmd,
	}

	taskOverride := &types.TaskOverride{
		ContainerOverrides: []types.ContainerOverride{containerOverride},
	}

	// Apply CPU/memory overrides at both the task and container level.
	// Task-level overrides use *string, container-level overrides use *int32.
	if cpuOverride != "" {
		taskOverride.Cpu = aws.String(cpuOverride)
		cpuInt, err := strconv.ParseInt(cpuOverride, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid cpu override value %q: %w", cpuOverride, err)
		}
		taskOverride.ContainerOverrides[0].Cpu = aws.Int32(int32(cpuInt))
	}
	if memoryOverride != "" {
		taskOverride.Memory = aws.String(memoryOverride)
		memInt, err := strconv.ParseInt(memoryOverride, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("invalid memory override value %q: %w", memoryOverride, err)
		}
		taskOverride.ContainerOverrides[0].Memory = aws.Int32(int32(memInt))
	}

	runTaskInput := &ecs.RunTaskInput{
		Cluster:        &cluster,
		TaskDefinition: &taskDef,
		Overrides:      taskOverride,
	}

	// Use CapacityProviderStrategy if available, otherwise use LaunchType
	if len(capacityProviderStrategy) > 0 {
		runTaskInput.CapacityProviderStrategy = capacityProviderStrategy
	} else {
		runTaskInput.LaunchType = types.LaunchType(tdef.RequiresCompatibilities[0])
	}

	// Only set NetworkConfiguration if service has network configuration
	if len(subnets) > 0 || len(securityGroups) > 0 {
		runTaskInput.NetworkConfiguration = &types.NetworkConfiguration{
			AwsvpcConfiguration: &types.AwsVpcConfiguration{
				Subnets:        subnets,
				SecurityGroups: securityGroups,
				AssignPublicIp: "ENABLED", // FIXME: Public IP is not needed (mostly)
			},
		}
	}

	output, err := clients.ECS.RunTask(ctx, runTaskInput)
	if err != nil {
		return nil, fmt.Errorf("failed to run task: %w", err)
	}

	executedTask, err := utils.SafeGetFirstPtr(output.Tasks, "no tasks found in response")
	if err != nil {
		return nil, fmt.Errorf("failed to get executed task: %w", err)
	}

	if executedTask.TaskArn == nil {
		return nil, errors.New("executed task has no ARN")
	}

	result := &ExecuteResult{
		TaskDefinition:    taskDef,
		TaskArn:           *executedTask.TaskArn,
		NewTaskDefCreated: newTaskDefCreated,
		Finished:          false,
		LogGroup:          tdef.LogGroup,
		LogStreamPrefix:   tdef.LogStreamPrefix,
		ContainerName:     tdef.Name,
	}

	return result, nil
}
