package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/meap/runecs/internal/ecs"
	"github.com/spf13/cobra"
)

var boldStyle = lipgloss.NewStyle().Bold(true)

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

func showLogs(cmd *cobra.Command, ctx context.Context, clients *ecs.AWSClients, cluster, service string) error {
	cmd.Printf("Fetching logs from the last hour for service %s...\n", boldStyle.Render(cluster+"/"+service))

	oneHourAgo := time.Now().Add(-time.Hour).Unix() * 1000
	displayedCount := 0

	err := ecs.StreamServiceLogs(ctx, clients, cluster, service, &oneHourAgo, func(log ecs.LogEntry) {
		timestamp := time.Unix(log.Timestamp/1000, (log.Timestamp%1000)*1000000)
		cmd.Printf("%s %s\n", timestamp.Format("2006-01-02 15:04:05"), log.Message)

		displayedCount++
	})
	if err != nil && displayedCount > 0 {
		return fmt.Errorf("log output for service %s/%s is incomplete, stopped after %d entries: %w", cluster, service, displayedCount, err)
	}

	if err != nil {
		return fmt.Errorf("failed to get logs for service %s/%s: %w", cluster, service, err)
	}

	if displayedCount == 0 {
		cmd.Println("No logs found in the last hour")

		return nil
	}

	cmd.Printf("\nDisplayed %d log entries\n", displayedCount)

	return nil
}

func followLogs(cmd *cobra.Command, ctx context.Context, clients *ecs.AWSClients, cluster, service string) error {
	cmd.Printf("Starting live tail for service %s...\n", boldStyle.Render(cluster+"/"+service))
	logChan, closeFunc, err := ecs.TailServiceLogs(ctx, clients, cluster, service)
	if err != nil {
		return fmt.Errorf("failed to start tailing logs: %w", err)
	}

	defer closeFunc()

	cmd.Println("Connected. Streaming logs (press Ctrl+C to stop)...")

	for {
		select {
		case <-ctx.Done():
			cmd.Println("\nLog stream closed")

			return nil
		case log, ok := <-logChan:
			if !ok {
				cmd.Println("\nLog stream closed")

				return nil
			}

			timestamp := time.Unix(log.Timestamp/1000, (log.Timestamp%1000)*1000000)
			cmd.Printf("%s %s\n", timestamp.Format("2006-01-02 15:04:05"), log.Message)
		}
	}
}

func init() {
	rootCmd.AddCommand(newLogsCommand())
}
