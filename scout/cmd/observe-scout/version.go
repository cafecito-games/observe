// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

type versionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	Date      string `json:"date"`
	GoVersion string `json:"go_version"`
}

func (app *cliApp) newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print observe-scout version and build metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := versionInfo{
				Version:   version,
				Commit:    commit,
				Date:      date,
				GoVersion: runtime.Version(),
			}
			if app.jsonOutput {
				return app.writeJSON(cmd, info)
			}
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "observe-scout %s (commit %s, built %s, %s)\n", info.Version, info.Commit, info.Date, info.GoVersion)
			return runtimeError(err)
		},
	}
}
