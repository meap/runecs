package ecs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
)

type fakeEvent struct {
	EventID       string `json:"eventId"`
	LogStreamName string `json:"logStreamName"`
	Message       string `json:"message"`
	Timestamp     int64  `json:"timestamp"`
}

type fakeCloudWatch struct {
	events              []fakeEvent
	streamMissing       bool
	requestedStartTimes []int64
}

func (f *fakeCloudWatch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")

	if f.streamMissing {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"__type":"ResourceNotFoundException","message":"The specified log stream does not exist."}`))

		return
	}

	var request struct {
		StartTime int64  `json:"startTime"`
		NextToken string `json:"nextToken"`
	}

	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	f.requestedStartTimes = append(f.requestedStartTimes, request.StartTime)

	matching := slices.DeleteFunc(slices.Clone(f.events), func(event fakeEvent) bool {
		return event.Timestamp < request.StartTime
	})

	onePerPage := map[string]any{"events": []fakeEvent{}}
	position := len(request.NextToken)

	if position < len(matching) {
		onePerPage["events"] = matching[position : position+1]
	}

	if position+1 < len(matching) {
		onePerPage["nextToken"] = request.NextToken + "x"
	}

	err = json.NewEncoder(w).Encode(onePerPage)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func newTestClients(endpoint string) *AWSClients {
	credentials := aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
	})

	return &AWSClients{
		ECS: ecs.New(ecs.Options{
			BaseEndpoint: aws.String(endpoint), Region: "eu-west-1", Credentials: credentials,
		}),
		CloudWatchLogs: cloudwatchlogs.New(cloudwatchlogs.Options{
			BaseEndpoint: aws.String(endpoint), Region: "eu-west-1", Credentials: credentials,
		}),
	}
}

func newTestFollower(t *testing.T, fake *fakeCloudWatch) (*taskLogFollower, *[]string) {
	t.Helper()

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	messages := &[]string{}

	return &taskLogFollower{
		client:        newTestClients(server.URL).CloudWatchLogs,
		logGroup:      "group",
		logStreamName: "stream",
		startTime:     1_000,
		seenEventIDs:  map[string]struct{}{},
		onLog:         func(entry LogEntry) { *messages = append(*messages, entry.Message) },
	}, messages
}

func event(id, message string, timestamp int64) fakeEvent {
	return fakeEvent{EventID: id, LogStreamName: "stream", Message: message, Timestamp: timestamp}
}

func assertMessages(t *testing.T, got *[]string, want ...string) {
	t.Helper()

	if !slices.Equal(*got, want) {
		t.Fatalf("got messages %q, want %q", *got, want)
	}
}

func TestFollowerReadsAllPagesAndKeepsIdenticalMessages(t *testing.T) {
	t.Parallel()

	follower, messages := newTestFollower(t, &fakeCloudWatch{events: []fakeEvent{
		event("1", "tick", 2_000), event("2", "tick", 2_000), event("3", "done", 3_000),
	}})

	err := follower.emitRecent(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	assertMessages(t, messages, "tick", "tick", "done")
}

func TestFollowerEmitsLateEventsOnce(t *testing.T) {
	t.Parallel()

	now := time.Now().UnixMilli()
	fake := &fakeCloudWatch{events: []fakeEvent{event("1", "start", now-300_000), event("2", "later", now-1_000)}}
	follower, messages := newTestFollower(t, fake)

	err := follower.emitRecent(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	fake.events = append(fake.events, event("3", "late within overlap", now-10_000), event("4", "late before overlap", now-200_000))

	err = follower.emitRecent(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	assertMessages(t, messages, "start", "later", "late within overlap")

	err = follower.emitRemaining(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	assertMessages(t, messages, "start", "later", "late within overlap", "late before overlap")
}

func TestFollowerRecoversWhenStreamAppears(t *testing.T) {
	t.Parallel()

	fake := &fakeCloudWatch{streamMissing: true, events: []fakeEvent{event("1", "start", 2_000)}}
	follower, messages := newTestFollower(t, fake)

	err := follower.emitRecent(t.Context())
	if err == nil {
		t.Fatal("expected an error while the stream is missing")
	}

	fake.streamMissing = false

	err = follower.emitRecent(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	assertMessages(t, messages, "start")
}

func TestFollowerStopsRereadingOldEventsWhenTaskIsQuiet(t *testing.T) {
	t.Parallel()

	fake := &fakeCloudWatch{events: []fakeEvent{event("1", "burst", 2_000)}}
	follower, messages := newTestFollower(t, fake)
	firstReadStartedAt := time.Now().UnixMilli()

	for range 2 {
		err := follower.emitRecent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
	}

	assertMessages(t, messages, "burst")

	if len(fake.requestedStartTimes) != 2 {
		t.Fatalf("got %d requests, want 2", len(fake.requestedStartTimes))
	}

	oldestExpected := firstReadStartedAt - lateEventOverlap.Milliseconds()
	if got := fake.requestedStartTimes[1]; got < oldestExpected {
		t.Fatalf("second read started at %d, want at least %d", got, oldestExpected)
	}
}

func TestFollowerKeepsCutoffAfterFailedRead(t *testing.T) {
	t.Parallel()

	follower, _ := newTestFollower(t, &fakeCloudWatch{streamMissing: true})
	follower.readUpTo = 5_000

	err := follower.emitRecent(t.Context())
	if err == nil {
		t.Fatal("expected an error while the stream is missing")
	}

	if follower.readUpTo != 5_000 {
		t.Fatalf("cutoff moved to %d after a failed read", follower.readUpTo)
	}
}

const (
	firstTaskStream  = "prefix/app/first"
	secondTaskStream = "prefix/app/second"
)

type logPageRequest struct {
	LogStreamNames []string `json:"logStreamNames"`
	NextToken      string   `json:"nextToken"`
}

type fakeServiceWithTwoTasks struct {
	logPage         func(r *http.Request, stream, nextToken string) (int, string)
	readLogsStreams []string
}

func (f *fakeServiceWithTwoTasks) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}

	_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	status, response := http.StatusOK, ""

	switch operation {
	case "DescribeServices":
		response = `{"services":[{"taskDefinition":"arn:aws:ecs:eu-west-1:1:task-definition/web:1"}]}`
	case "ListTaskDefinitions":
		response = `{"taskDefinitionArns":["arn:aws:ecs:eu-west-1:1:task-definition/web:1"]}`
	case "DescribeTaskDefinition":
		response = `{"taskDefinition":{"family":"web","containerDefinitions":[{"name":"app","logConfiguration":{
			"logDriver":"awslogs","options":{"awslogs-group":"group","awslogs-stream-prefix":"prefix"}}}]}}`
	case "ListTasks":
		response = `{"taskArns":["arn:aws:ecs:eu-west-1:1:task/c/first","arn:aws:ecs:eu-west-1:1:task/c/second"]}`
	case "FilterLogEvents":
		var request logPageRequest

		err = json.Unmarshal(body, &request)
		if err != nil {
			return
		}

		stream := request.LogStreamNames[0]
		f.readLogsStreams = append(f.readLogsStreams, stream)
		status, response = f.logPage(r, stream, request.NextToken)
	}

	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(response))
}

func getTestServiceLogs(ctx context.Context, t *testing.T, fake *fakeServiceWithTwoTasks) ([]LogEntry, error) {
	t.Helper()

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	return GetServiceLogs(ctx, newTestClients(server.URL), "c", "web", nil)
}

func firstPageWithMore(stream string) (int, string) {
	return http.StatusOK, `{"nextToken":"more","events":[{"eventId":"1","logStreamName":"` + stream + `","message":"hello","timestamp":1}]}`
}

func TestGetServiceLogsFailsWhenLaterPageFails(t *testing.T) {
	t.Parallel()

	logs, err := getTestServiceLogs(t.Context(), t, &fakeServiceWithTwoTasks{
		logPage: func(_ *http.Request, stream, nextToken string) (int, string) {
			if nextToken == "" {
				return firstPageWithMore(stream)
			}

			return http.StatusBadRequest, `{"__type":"AccessDeniedException","message":"denied"}`
		},
	})
	if err == nil || !strings.Contains(err.Error(), "AccessDeniedException") {
		t.Fatalf("got error %v, want AccessDeniedException", err)
	}

	if logs != nil {
		t.Fatalf("got partial logs %v", logs)
	}
}

func TestGetServiceLogsStopsWhenCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	fake := &fakeServiceWithTwoTasks{
		logPage: func(r *http.Request, stream, nextToken string) (int, string) {
			if nextToken == "" {
				return firstPageWithMore(stream)
			}

			cancel()
			<-r.Context().Done()

			return http.StatusOK, `{}`
		},
	}

	_, err := getTestServiceLogs(ctx, t, fake)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}

	if slices.Contains(fake.readLogsStreams, secondTaskStream) {
		t.Fatal("read the second task's logs after cancellation")
	}
}

func TestGetServiceLogsSkipsMissingStream(t *testing.T) {
	t.Parallel()

	logs, err := getTestServiceLogs(t.Context(), t, &fakeServiceWithTwoTasks{
		logPage: func(_ *http.Request, stream, _ string) (int, string) {
			if stream == firstTaskStream {
				return http.StatusBadRequest, `{"__type":"ResourceNotFoundException","message":"missing"}`
			}

			return http.StatusOK, `{"events":[{"eventId":"1","logStreamName":"` + stream + `","message":"hello","timestamp":1}]}`
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(logs) != 1 || logs[0].StreamName != secondTaskStream {
		t.Fatalf("got logs %v, want one entry from %s", logs, secondTaskStream)
	}
}
