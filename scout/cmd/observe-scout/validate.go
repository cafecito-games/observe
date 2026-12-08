// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/scout/config"
)

type validateResult struct {
	Valid    bool     `json:"valid"`
	Config   string   `json:"config"`
	Warnings []string `json:"warnings,omitempty"`
	Error    string   `json:"error,omitempty"`
}

func (app *cliApp) newValidateCommand() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate an observe-scout configuration file fail-closed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(configPath) == "" {
				return &cliError{
					exitCode: exitCodeUsage,
					message:  "--config path is required",
					payload: validateResult{
						Valid:  false,
						Config: configPath,
						Error:  "--config path is required",
					},
				}
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return &cliError{
					exitCode: exitCodeFailure,
					message:  err.Error(),
					err:      err,
					payload: validateResult{
						Valid:  false,
						Config: configPath,
						Error:  err.Error(),
					},
				}
			}

			var warnings []string
			if err := cfg.CheckCheckpointDir(); err != nil {
				warnings = append(warnings, err.Error())
			}
			warnings = append(warnings, cfg.CheckLogGlobs()...)

			for _, w := range warnings {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
			}

			if app.jsonOutput {
				return app.writeJSON(cmd, validateResult{
					Valid:    true,
					Config:   configPath,
					Warnings: warnings,
				})
			}

			_, err = fmt.Fprintln(cmd.OutOrStdout(), "config valid")
			return runtimeError(err)
		},
	}

	cmd.Flags().StringVarP(&configPath, "config", "c", "", "Path to observe-scout YAML configuration file")
	return cmd
}
