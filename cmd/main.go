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

package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		commandsWithoutService := []string{"completion", "help", "list", "version"}
		serviceValue := cmd.Flag("service").Value.String()

		serviceRequired := !slices.Contains(commandsWithoutService, cmd.Name())

		if clusterFlag := cmd.Flags().Lookup("cluster"); clusterFlag != nil && clusterFlag.Value.String() != "" {
			if serviceValue != "" {
				return errors.New("--service and --cluster are mutually exclusive")
			}
			serviceRequired = false
		}

		if serviceRequired && serviceValue == "" {
			return errors.New("--service flag is required for this command")
		}

		return nil
	},
}

func init() {
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.PersistentFlags().String("service", "", "service name (cluster/service)")
	rootCmd.PersistentFlags().String("profile", "", "AWS profile to use for credentials")
}

func parseServiceFlag() (string, string, error) {
	serviceValue := rootCmd.Flag("service").Value.String()

	var cluster, service string
	parsed := strings.Split(serviceValue, "/")
	if len(parsed) == 2 {
		cluster = parsed[0]
		service = parsed[1]
	} else if serviceValue != "" {
		return "", "", fmt.Errorf("invalid service name %s", serviceValue)
	}

	if cluster == "" || service == "" {
		return "", "", errors.New("missing cluster or service configuration")
	}

	return cluster, service, nil
}

func Execute() {
	newerVersion := startUpdateCheck(version.Version)

	executedCmd, err := rootCmd.ExecuteC()
	if !isShellCompletion(executedCmd) {
		printUpdateNotice(executedCmd, version.Version, <-newerVersion)
	}

	if err != nil {
		os.Exit(1)
	}
}
