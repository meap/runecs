package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	awsecs "github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/meap/runecs/internal/ecs"
)

type redirectTransport struct {
	host string
}

func (r redirectTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	redirected := request.Clone(request.Context())
	redirected.URL.Host = r.host

	return http.DefaultTransport.RoundTrip(redirected)
}

func writeStreamMessage(t *testing.T, w io.Writer, messageType, name, payload string) {
	t.Helper()

	var headers eventstream.Headers

	headers.Set(":message-type", eventstream.StringValue(messageType))
	headers.Set(":"+messageType+"-type", eventstream.StringValue(name))
	headers.Set(":content-type", eventstream.StringValue("application/json"))

	err := eventstream.NewEncoder().Encode(w, eventstream.Message{Headers: headers, Payload: []byte(payload)})
	if err != nil {
		t.Errorf("failed to write stream message: %v", err)
	}
}

func newLiveTailServer(t *testing.T, endStream func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()

	responses := map[string]string{
		"FilterLogEvents": `{"events":[
			{"eventId":"1","logStreamName":"prefix/app/1","message":"first","timestamp":1000},
			{"eventId":"2","logStreamName":"prefix/app/1","message":"second","timestamp":2000},
			{"eventId":"3","logStreamName":"prefix/app/1","message":"third","timestamp":3000}]}`,
		"DescribeServices": `{"services":[{"taskDefinition":"arn:aws:ecs:eu-west-1:1:task-definition/web:1"}]}`,
		"DescribeTaskDefinition": `{"taskDefinition":{"family":"web","containerDefinitions":[{"name":"app","logConfiguration":{
			"logDriver":"awslogs","options":{"awslogs-group":"group","awslogs-stream-prefix":"prefix"}}}]}}`,
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")

		switch operation {
		case "":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = io.WriteString(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>`+
				`<Arn>arn:aws:iam::1:user/x</Arn><Account>1</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
		case "StartLiveTail":
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			writeStreamMessage(t, w, "event", "initial-response", `{}`)
			writeStreamMessage(t, w, "event", "sessionStart", `{}`)
			writeStreamMessage(t, w, "event", "sessionUpdate",
				`{"sessionResults":[{"logStreamName":"prefix/app/0123456789abcdef","message":"hello","timestamp":1000}]}`)

			_ = http.NewResponseController(w).Flush()

			endStream(w, r)
		default:
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			_, _ = io.WriteString(w, responses[operation])
		}
	}))
	t.Cleanup(server.Close)

	return server
}

func newLiveTailClients(t *testing.T, server *httptest.Server) *ecs.AWSClients {
	t.Helper()

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}

	config := aws.Config{
		BaseEndpoint: aws.String(server.URL),
		Region:       "eu-west-1",
		HTTPClient:   &http.Client{Transport: redirectTransport{host: serverURL.Host}},
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	}

	return &ecs.AWSClients{
		ECS:            awsecs.NewFromConfig(config),
		CloudWatchLogs: cloudwatchlogs.NewFromConfig(config),
		STS:            sts.NewFromConfig(config),
		Region:         config.Region,
	}
}

func followTestLogs(ctx context.Context, t *testing.T, stdout io.Writer, endStream func(w http.ResponseWriter, r *http.Request)) error {
	t.Helper()

	cmd := newLogsCommand()
	cmd.SetOut(stdout)
	cmd.SetErr(io.Discard)

	return followLogs(cmd, ctx, newLiveTailClients(t, newLiveTailServer(t, endStream)), "c", "web")
}

func assertOnlyLogEntryOnStdout(t *testing.T, stdout string) {
	t.Helper()

	if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, " 01234567 hello\n") {
		t.Fatalf("got stdout %q, want only the log entry", stdout)
	}
}

func TestFollowLogsFailsWhenStreamEndsUnexpectedly(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		endStream func(w http.ResponseWriter, r *http.Request)
		wantError string
	}{
		"session timeout": {
			endStream: func(w http.ResponseWriter, _ *http.Request) {
				writeStreamMessage(t, w, "exception", "SessionTimeoutException", `{"message":"session timed out"}`)
			},
			wantError: "SessionTimeoutException",
		},
		"dropped connection": {
			endStream: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
			wantError: "ended unexpectedly",
		},
		"stream closed by server": {
			endStream: func(http.ResponseWriter, *http.Request) {},
			wantError: "ended unexpectedly",
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stdout := &bytes.Buffer{}

			err := followTestLogs(t.Context(), t, stdout, test.endStream)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("got error %v, want %q", err, test.wantError)
			}

			assertOnlyLogEntryOnStdout(t, stdout.String())
		})
	}
}

type cancelAfterWrite struct {
	bytes.Buffer

	cancel context.CancelFunc
}

func (c *cancelAfterWrite) Write(p []byte) (int, error) {
	defer c.cancel()

	return c.Buffer.Write(p)
}

func TestFollowLogsSucceedsWhenCancelled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	stdout := &cancelAfterWrite{cancel: cancel}

	err := followTestLogs(ctx, t, stdout, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if err != nil {
		t.Fatal(err)
	}

	assertOnlyLogEntryOnStdout(t, stdout.String())
}

var errDiskFull = errors.New("no space left on device")

type fullDisk struct {
	remainingWrites int
	attempts        int
}

func (d *fullDisk) Write(p []byte) (int, error) {
	d.attempts++

	if d.remainingWrites == 0 {
		return 0, errDiskFull
	}

	d.remainingWrites--

	return len(p), nil
}

func TestFollowLogsStopsWhenOutputCannotBeWritten(t *testing.T) {
	t.Parallel()

	err := followTestLogs(t.Context(), t, &fullDisk{}, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	if !errors.Is(err, errDiskFull) {
		t.Fatalf("got error %v, want %v", err, errDiskFull)
	}
}

func TestShowLogsStopsWhenOutputCannotBeWritten(t *testing.T) {
	t.Parallel()

	stdout := &fullDisk{remainingWrites: 1}
	cmd := newLogsCommand()
	cmd.SetOut(stdout)
	cmd.SetErr(io.Discard)

	err := showLogs(cmd, t.Context(), newLiveTailClients(t, newLiveTailServer(t, nil)), "c", "web")
	if !errors.Is(err, errDiskFull) || !strings.Contains(err.Error(), "stopped after 1 entries") {
		t.Fatalf("got error %v, want incomplete output after 1 entry", err)
	}

	if stdout.attempts != 2 {
		t.Fatalf("got %d write attempts, want 2", stdout.attempts)
	}
}

func TestFollowLogsWarnsOnceWhenLogsAreSampled(t *testing.T) {
	t.Parallel()

	for sampled, wantWarnings := range map[string]int{"true": 1, "false": 0} {
		t.Run("sampled "+sampled, func(t *testing.T) {
			t.Parallel()

			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			cmd := newLogsCommand()
			cmd.SetOut(stdout)
			cmd.SetErr(stderr)

			server := newLiveTailServer(t, func(w http.ResponseWriter, _ *http.Request) {
				for range 2 {
					writeStreamMessage(t, w, "event", "sessionUpdate", `{"sessionMetadata":{"sampled":`+sampled+`},
						"sessionResults":[{"logStreamName":"prefix/app/1","message":"busy","timestamp":1000}]}`)
				}
			})

			err := followLogs(cmd, t.Context(), newLiveTailClients(t, server), "c", "web")
			if !errors.Is(err, errLogStreamDisconnected) {
				t.Fatalf("got error %v, want %v", err, errLogStreamDisconnected)
			}

			if got := strings.Count(stderr.String(), "only a sample"); got != wantWarnings {
				t.Fatalf("got %d warnings, want %d", got, wantWarnings)
			}

			if got := strings.Count(stdout.String(), " busy\n"); got != 2 {
				t.Fatalf("got %d entries on stdout, want 2", got)
			}
		})
	}
}
