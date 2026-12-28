package ecs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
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

func newTestFollower(t *testing.T, fake *fakeCloudWatch) (*taskLogFollower, *[]string) {
	t.Helper()

	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	messages := &[]string{}

	return &taskLogFollower{
		client: cloudwatchlogs.New(cloudwatchlogs.Options{
			BaseEndpoint: aws.String(server.URL),
			Region:       "eu-west-1",
			Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
			}),
		}),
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
