package cmd

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/meap/runecs/internal/update"
	"github.com/spf13/cobra"
)

const updateCheckTimeout = time.Second

func startUpdateCheck(currentVersion string) <-chan string {
	newerVersion := make(chan string, 1)

	if !isInteractive() {
		close(newerVersion)

		return newerVersion
	}

	go func() {
		defer close(newerVersion)

		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()

		found, err := update.NewerVersion(ctx, currentVersion)
		if err != nil {
			slog.Debug("failed to check for a new version", "error", err)
		}

		newerVersion <- found
	}()

	return newerVersion
}

func isInteractive() bool {
	return os.Getenv("CI") == "" && term.IsTerminal(os.Stderr.Fd())
}

func printUpdateNotice(cmd *cobra.Command, currentVersion, newerVersion string) {
	if newerVersion == "" {
		return
	}

	cmd.PrintErrf("\nA new version of runecs is available: %s → %s\n%s\n", currentVersion, newerVersion, update.LatestReleaseURL)
}

func isShellCompletion(cmd *cobra.Command) bool {
	completionCommands := []string{"completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}

	return slices.Contains(completionCommands, cmd.Name())
}
