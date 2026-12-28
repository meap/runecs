package ecs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
)

const (
	runningWithoutRuntimeID = `{"tasks":[{"taskArn":"arn:aws:ecs:eu-west-1:1:task/c/abc","lastStatus":"PENDING",
		"containers":[{"name":"sidecar","runtimeId":"sidecar-id"},{"name":"app"}]}]}`
	runningWithRuntimeID = `{"tasks":[{"taskArn":"arn:aws:ecs:eu-west-1:1:task/c/abc","lastStatus":"RUNNING",
		"containers":[{"name":"sidecar","runtimeId":"sidecar-id"},{"name":"app","runtimeId":"app-id"}]}]}`
	stoppedWithRuntimeID = `{"tasks":[{"taskArn":"arn:aws:ecs:eu-west-1:1:task/c/abc","lastStatus":"STOPPED",
		"containers":[{"name":"sidecar","runtimeId":"sidecar-id","exitCode":0},{"name":"app","runtimeId":"app-id","exitCode":0}]}]}`
	stoppedWithoutRuntimeID = `{"tasks":[{"taskArn":"arn:aws:ecs:eu-west-1:1:task/c/abc","lastStatus":"STOPPED",
		"containers":[{"name":"app","exitCode":0}]}]}`
)

type fakeWaitedTask struct {
	statuses    []string
	readStreams []string
}

func (f *fakeWaitedTask) Do(r *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	recorder.Header().Set("Content-Type", "application/x-amz-json-1.1")

	if strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".DescribeTasks") {
		status := f.statuses[0]
		f.statuses = f.statuses[1:]
		_, _ = recorder.WriteString(status)

		return recorder.Result(), nil
	}

	var request logPageRequest

	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		return nil, err
	}

	f.readStreams = append(f.readStreams, request.LogStreamNames...)
	_, _ = recorder.WriteString(logPageJSON(request.LogStreamNames[0], "hello", ""))

	return recorder.Result(), nil
}

func TestWaitForTaskResolvesLogStream(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		prefix       string
		logGroup     string
		statuses     []string
		wantStreams  []string
		wantMessages []string
	}{
		"prefix": {
			prefix: "prefix", logGroup: "group",
			statuses:     []string{runningWithRuntimeID, stoppedWithRuntimeID},
			wantStreams:  []string{"prefix/app/abc", "prefix/app/abc"},
			wantMessages: []string{"hello"},
		},
		"no prefix, runtime ID appears later": {
			logGroup:     "group",
			statuses:     []string{runningWithoutRuntimeID, runningWithRuntimeID, stoppedWithRuntimeID},
			wantStreams:  []string{"app-id", "app-id"},
			wantMessages: []string{"hello"},
		},
		"no prefix, runtime ID first seen when stopped": {
			logGroup:     "group",
			statuses:     []string{runningWithoutRuntimeID, stoppedWithRuntimeID},
			wantStreams:  []string{"app-id"},
			wantMessages: []string{"hello"},
		},
		"no prefix, runtime ID never appears": {
			logGroup: "group",
			statuses: []string{runningWithoutRuntimeID, stoppedWithoutRuntimeID},
		},
		"no CloudWatch logging": {
			statuses: []string{runningWithRuntimeID, stoppedWithRuntimeID},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				fake := &fakeWaitedTask{statuses: test.statuses}
				clients := newTestClients("http://fake")
				clients.ECS = ecs.New(clients.ECS.Options(), func(o *ecs.Options) { o.HTTPClient = fake })
				clients.CloudWatchLogs = cloudwatchlogs.New(clients.CloudWatchLogs.Options(), func(o *cloudwatchlogs.Options) {
					o.HTTPClient = fake
				})

				result := &ExecuteResult{
					TaskArn:         "arn:aws:ecs:eu-west-1:1:task/c/abc",
					LogGroup:        test.logGroup,
					LogStreamPrefix: test.prefix,
					ContainerName:   "app",
				}
				messages := &[]string{}

				err := WaitForTask(t.Context(), clients, "c", result, func(entry LogEntry) {
					*messages = append(*messages, entry.Message)
				})
				if err != nil {
					t.Fatal(err)
				}

				if !result.Finished {
					t.Fatal("task was not reported as finished")
				}

				if !slices.Equal(fake.readStreams, test.wantStreams) {
					t.Fatalf("read streams %q, want %q", fake.readStreams, test.wantStreams)
				}

				assertMessages(t, messages, test.wantMessages...)
			})
		})
	}
}
