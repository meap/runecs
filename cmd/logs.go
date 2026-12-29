package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/meap/runecs/internal/ecs"
	"github.com/spf13/cobra"
)

const shortTaskIDLength = 8

var boldStyle = lipgloss.NewStyle().Bold(true)

var errLogStreamDisconnected = errors.New("connection to CloudWatch logs was lost")

func newLogsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:                   "logs",
		Short:                 "Show logs for the service",
		DisableFlagsInUseLine: true,
		RunE:                  logsHandler,
	}

	cmd.PersistentFlags().BoolP("follow", "f", false, "follow log output")

	return cmd
}

func logsHandler(cmd *cobra.Command, args []string) error {
	cluster, service, err := parseServiceFlag()
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	profile := rootCmd.Flag("profile").Value.String()
	clients, err := ecs.NewAWSClients(ctx, profile)
	if err != nil {
		return fmt.Errorf("failed to initialize AWS clients: %w", err)
	}

	follow, err := cmd.Flags().GetBool("follow")
	if err != nil {
		return fmt.Errorf("failed to get follow flag: %w", err)
	}

	if follow {
		return followLogs(cmd, ctx, clients, cluster, service)
	}

	return showLogs(cmd, ctx, clients, cluster, service)
}

func shortTaskID(logStreamName string) string {
	taskID := path.Base(logStreamName)

	return taskID[:min(len(taskID), shortTaskIDLength)]
}

func printLogEntry(cmd *cobra.Command, entry ecs.LogEntry) error {
	timestamp := time.UnixMilli(entry.Timestamp).Format("2006-01-02 15:04:05")

	_, err := fmt.Fprintf(cmd.OutOrStdout(), "%s %s %s\n", timestamp, shortTaskID(entry.StreamName), entry.Message)
	if err != nil {
		return fmt.Errorf("failed to write log entry: %w", err)
	}

	return nil
}

func showLogs(cmd *cobra.Command, ctx context.Context, clients *ecs.AWSClients, cluster, service string) error {
	cmd.PrintErrf("Fetching logs from the last hour for service %s...\n", boldStyle.Render(cluster+"/"+service))

	oneHourAgo := time.Now().Add(-time.Hour).Unix() * 1000
	displayedCount := 0

	err := ecs.StreamServiceLogs(ctx, clients, cluster, service, &oneHourAgo, func(log ecs.LogEntry) error {
		err := printLogEntry(cmd, log)
		if err != nil {
			return err
		}

		displayedCount++

		return nil
	})
	if err != nil && displayedCount > 0 {
		return fmt.Errorf("log output for service %s/%s is incomplete, stopped after %d entries: %w", cluster, service, displayedCount, err)
	}

	if err != nil {
		return fmt.Errorf("failed to get logs for service %s/%s: %w", cluster, service, err)
	}

	if displayedCount == 0 {
		cmd.PrintErrln("No logs found in the last hour")

		return nil
	}

	cmd.PrintErrf("\nDisplayed %d log entries\n", displayedCount)

	return nil
}

func followLogs(cmd *cobra.Command, ctx context.Context, clients *ecs.AWSClients, cluster, service string) error {
	cmd.PrintErrf("Starting live tail for service %s...\n", boldStyle.Render(cluster+"/"+service))
	logChan, closeStream, err := ecs.TailServiceLogs(ctx, clients, cluster, service)
	if err != nil {
		return fmt.Errorf("failed to start tailing logs: %w", err)
	}

	defer func() { _ = closeStream() }()

	cmd.PrintErrln("Connected. Streaming logs (press Ctrl+C to stop)...")

	sampleWarningShown := false

	for {
		select {
		case <-ctx.Done():
			cmd.PrintErrln("\nLog stream closed")

			return nil
		case log, ok := <-logChan:
			if !ok {
				streamErr := closeStream()

				if ctx.Err() != nil {
					cmd.PrintErrln("\nLog stream closed")

					return nil
				}

				if streamErr == nil {
					streamErr = errLogStreamDisconnected
				}

				return fmt.Errorf("log stream for service %s/%s ended unexpectedly: %w", cluster, service, streamErr)
			}

			if log.Sampled && !sampleWarningShown {
				cmd.PrintErrln("Warning: the service logs more than 500 entries per second, AWS sends only a sample and some entries are missing")

				sampleWarningShown = true
			}

			err = printLogEntry(cmd, log)
			if err != nil {
				return err
			}
		}
	}
}

func init() {
	rootCmd.AddCommand(newLogsCommand())
}
