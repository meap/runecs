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
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecsTypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/meap/runecs/internal/utils"
)

func getLogStreamPrefix(ctx context.Context, client *ecs.Client, taskDefinitionArn string) (string, string, string, error) {
	resp, err := client.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{
		TaskDefinition: &taskDefinitionArn,
	})
	if err != nil {
		return "", "", "", fmt.Errorf("failed to describe task definition %s: %w", taskDefinitionArn, err)
	}

	containerDef, err := utils.SafeGetFirstPtr(resp.TaskDefinition.ContainerDefinitions, "no container definitions found")
	if err != nil {
		return "", "", "", fmt.Errorf("failed to get container definition from task %s: %w", taskDefinitionArn, err)
	}

	if containerDef.Name == nil {
		return "", "", "", fmt.Errorf("container definition has no name in task %s", taskDefinitionArn)
	}

	var logGroup, logStreamPrefix string
	containerName := *containerDef.Name

	logConfig := containerDef.LogConfiguration
	if logConfig != nil && logConfig.LogDriver == ecsTypes.LogDriverAwslogs {
		logGroup = logConfig.Options["awslogs-group"]
		logStreamPrefix = logConfig.Options["awslogs-stream-prefix"]
	}

	return logGroup, logStreamPrefix, containerName, nil
}

func StreamServiceLogs(ctx context.Context, clients *AWSClients, cluster, service string, startTime *int64, onLog func(LogEntry) error) error {
	deployedTaskDefArn, err := deployedTaskDefinitionArn(ctx, cluster, service, clients.ECS)
	if err != nil {
		return fmt.Errorf("failed to get deployed task definition for service %s: %w", service, err)
	}

	logGroup, logStreamPrefix, containerName, err := getLogStreamPrefix(ctx, clients.ECS, deployedTaskDefArn)
	if err != nil {
		return fmt.Errorf("failed to get log configuration: %w", err)
	}

	if logGroup == "" || logStreamPrefix == "" {
		return fmt.Errorf("service %s does not have CloudWatch logging configured", service)
	}

	return forEachLogEvent(ctx, clients.CloudWatchLogs, &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:        aws.String(logGroup),
		LogStreamNamePrefix: aws.String(fmt.Sprintf("%s/%s/", logStreamPrefix, containerName)),
		StartTime:           startTime,
	}, func(_ string, entry LogEntry) error {
		return onLog(entry)
	})
}

func forEachLogEvent(ctx context.Context, cwClient *cloudwatchlogs.Client, input *cloudwatchlogs.FilterLogEventsInput, handle func(eventID string, entry LogEntry) error) error {
	paginator := cloudwatchlogs.NewFilterLogEventsPaginator(cwClient, input)

	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("failed to fetch log events from log group %s: %w", aws.ToString(input.LogGroupName), err)
		}

		for _, event := range page.Events {
			if event.LogStreamName == nil || event.Message == nil || event.Timestamp == nil {
				continue
			}

			err = handle(aws.ToString(event.EventId), LogEntry{
				StreamName: *event.LogStreamName,
				Message:    *event.Message,
				Timestamp:  *event.Timestamp,
			})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

const lateEventOverlap = time.Minute

type taskLogFollower struct {
	client        *cloudwatchlogs.Client
	logGroup      string
	logStreamName string
	startTime     int64
	readUpTo      int64
	seenEventIDs  map[string]struct{}
	onLog         func(LogEntry)
}

func (f *taskLogFollower) emitRecent(ctx context.Context) error {
	readStartedAt := time.Now().UnixMilli()

	err := f.emitUnseenSince(ctx, max(f.startTime, f.readUpTo-lateEventOverlap.Milliseconds()))
	if err != nil {
		return err
	}

	f.readUpTo = max(f.readUpTo, readStartedAt)

	return nil
}

func (f *taskLogFollower) emitRemaining(ctx context.Context) error {
	return f.emitUnseenSince(ctx, f.startTime)
}

func (f *taskLogFollower) emitUnseenSince(ctx context.Context, since int64) error {
	return forEachLogEvent(ctx, f.client, &cloudwatchlogs.FilterLogEventsInput{
		LogGroupName:   aws.String(f.logGroup),
		LogStreamNames: []string{f.logStreamName},
		StartTime:      aws.Int64(since),
	}, func(eventID string, entry LogEntry) error {
		if _, seen := f.seenEventIDs[eventID]; seen {
			return nil
		}

		f.seenEventIDs[eventID] = struct{}{}
		f.readUpTo = max(f.readUpTo, entry.Timestamp)
		f.onLog(entry)

		return nil
	})
}

func TailLogGroups(ctx context.Context, cwClient *cloudwatchlogs.Client, logGroupIdentifiers []string, logStreamPrefixes []string) (<-chan LogEntry, func() error, error) {
	startLiveTailInput := &cloudwatchlogs.StartLiveTailInput{
		LogGroupIdentifiers:   logGroupIdentifiers,
		LogStreamNamePrefixes: logStreamPrefixes,
	}

	response, err := cwClient.StartLiveTail(ctx, startLiveTailInput)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start live tail: %w", err)
	}

	stream := response.GetStream()
	logChan := make(chan LogEntry, 100)

	go func() {
		defer close(logChan)

		eventsChan := stream.Events()

		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-eventsChan:
				if !ok {
					return
				}

				switch e := event.(type) {
				case *types.StartLiveTailResponseStreamMemberSessionStart:
					continue
				case *types.StartLiveTailResponseStreamMemberSessionUpdate:
					sampled := e.Value.SessionMetadata != nil && e.Value.SessionMetadata.Sampled

					for _, logEvent := range e.Value.SessionResults {
						if logEvent.Message == nil || logEvent.Timestamp == nil || logEvent.LogStreamName == nil {
							continue
						}
						logEntry := LogEntry{
							StreamName: *logEvent.LogStreamName,
							Message:    *logEvent.Message,
							Timestamp:  *logEvent.Timestamp,
							Sampled:    sampled,
						}
						select {
						case logChan <- logEntry:
						case <-ctx.Done():
							return
						}
					}
				default:
					slog.Warn("unexpected event type received from log stream",
						"event_type", fmt.Sprintf("%T", event),
						"context", "CloudWatch logs live tail stream")
				}
			}
		}
	}()

	return logChan, stream.Close, nil
}

func TailServiceLogs(ctx context.Context, clients *AWSClients, cluster, service string) (<-chan LogEntry, func() error, error) {
	deployedTaskDefArn, err := deployedTaskDefinitionArn(ctx, cluster, service, clients.ECS)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get deployed task definition for service %s: %w", service, err)
	}

	logGroup, logStreamPrefix, containerName, err := getLogStreamPrefix(ctx, clients.ECS, deployedTaskDefArn)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get log configuration: %w", err)
	}

	if logGroup == "" || logStreamPrefix == "" {
		return nil, nil, fmt.Errorf("service %s does not have CloudWatch logging configured", service)
	}

	// Get the account ID using STS
	identity, err := clients.STS.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get caller identity: %w", err)
	}

	// Extract partition from caller's ARN to handle different AWS partitions
	partition, err := extractPartitionFromARN(*identity.Arn)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to extract partition from caller ARN: %w", err)
	}

	// Construct the LogGroup ARN with correct partition
	logGroupArn := buildARN(partition, "logs", clients.Region, *identity.Account, "log-group:"+logGroup)

	// Use LogStreamNamePrefixes to capture all streams for this service's containers
	logStreamPrefixPattern := fmt.Sprintf("%s/%s/", logStreamPrefix, containerName)

	return TailLogGroups(ctx, clients.CloudWatchLogs, []string{logGroupArn}, []string{logStreamPrefixPattern})
}
