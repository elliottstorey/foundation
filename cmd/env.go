package cmd

import (
	"fmt"
	"maps"
	"strconv"

	"github.com/elliottstorey/foundation/internal/caddy"
	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/envfile"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newEnvCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "env",
		Short: "Manage environment variables",
	}
	command.AddCommand(
		newEnvListCmd(),
		newEnvSetCmd(),
		newEnvRemoveCmd(),
	)
	return command
}

func newEnvListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls [service]",
		Short: "List environment variables for a service",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectName, err := resolveProject()
			if err != nil {
				return err
			}
			compose, err := docker.LoadCompose(projectName)
			if err != nil {
				return err
			}
			serviceName, err := resolveService(projectName, compose, args)
			if err != nil {
				return err
			}

			values, err := envfile.Read(paths.ServiceEnvFile(projectName, serviceName))
			if err != nil {
				return err
			}
			keys := envfile.SortedKeys(values)
			if len(keys) == 0 {
				ui.Muted(fmt.Sprintf("No environment variables set for %s/%s.", projectName, serviceName))
				return nil
			}
			if !ui.IsStdoutTTY() {
				for _, key := range keys {
					fmt.Printf("%s=%s\n", key, values[key])
				}
				return nil
			}
			var rows [][]string
			for _, key := range keys {
				rows = append(rows, []string{ui.KeyText(key), values[key]})
			}
			ui.PrintTable([]string{"key", "value"}, rows)
			return nil
		},
	}
}

func newEnvSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set [service] [K=V ...]",
		Short: "Set environment variables and redeploy",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectName, err := resolveProject()
			if err != nil {
				return err
			}
			compose, err := docker.LoadCompose(projectName)
			if err != nil {
				return err
			}
			serviceName, err := resolveService(projectName, compose, args)
			if err != nil {
				return err
			}

			var pairs []string
			if len(args) > 1 {
				pairs = args[1:]
			} else if ui.IsInteractive() {
				key, err := ui.PromptInput("Variable name", "API_KEY", "")
				if err != nil {
					return err
				}
				if key == "" {
					return fmt.Errorf("variable name is required")
				}
				value, err := ui.PromptInput("Variable value", "", "")
				if err != nil {
					return err
				}
				pairs = []string{key + "=" + value}
			} else {
				return fmt.Errorf("at least one KEY=VALUE pair is required")
			}

			envPath := paths.ServiceEnvFile(projectName, serviceName)
			values, err := envfile.Read(envPath)
			if err != nil {
				return err
			}
			previousValues := maps.Clone(values)

			service := compose.Services[serviceName]
			previousPort := service.Port()
			portChanged := false
			newPort := 0
			for _, pair := range pairs {
				key, value, err := envfile.ParsePair(pair)
				if err != nil {
					return err
				}
				values[key] = value
				if key == "PORT" {
					parsed, err := strconv.Atoi(value)
					if err != nil || parsed < 1 || parsed > 65535 {
						return fmt.Errorf("invalid PORT %q: expected 1-65535", value)
					}
					portChanged = true
					newPort = parsed
				}
			}

			if err := envfile.Write(envPath, values); err != nil {
				return err
			}

			if portChanged {
				service.SetPort(newPort)
				if err := docker.SaveCompose(projectName, compose); err != nil {
					_ = envfile.Write(envPath, previousValues)
					return err
				}
				entries, err := caddy.ReadEntries(projectName, serviceName)
				if err != nil {
					return err
				}
				if len(entries) > 0 {
					if err := caddy.WriteEntries(projectName, serviceName, entries, newPort); err != nil {
						return err
					}
					if err := caddy.ValidateAndReload(); err != nil {
						_ = caddy.WriteEntries(projectName, serviceName, entries, previousPort)
						if previousPort > 0 {
							service.SetPort(previousPort)
						} else {
							delete(service.Labels, docker.LabelPort)
						}
						_ = docker.SaveCompose(projectName, compose)
						_ = envfile.Write(envPath, previousValues)
						return err
					}
				}
			}

			ui.Step(fmt.Sprintf("Rolling out %s...", serviceName))
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Updated env for %s/%s", projectName, serviceName))
			return nil
		},
	}
}

func newEnvRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm [service] [K ...]",
		Short: "Remove environment variables and redeploy",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectName, err := resolveProject()
			if err != nil {
				return err
			}
			compose, err := docker.LoadCompose(projectName)
			if err != nil {
				return err
			}
			serviceName, err := resolveService(projectName, compose, args)
			if err != nil {
				return err
			}

			envPath := paths.ServiceEnvFile(projectName, serviceName)
			values, err := envfile.Read(envPath)
			if err != nil {
				return err
			}

			var keysToRemove []string
			if len(args) > 1 {
				keysToRemove = args[1:]
			} else if ui.IsInteractive() {
				existingKeys := envfile.SortedKeys(values)
				if len(existingKeys) == 0 {
					ui.Muted(fmt.Sprintf("No environment variables set for %s/%s.", projectName, serviceName))
					return nil
				}
				keysToRemove, err = ui.PromptMultiSelect("Which variables?", existingKeys)
				if err != nil {
					return err
				}
				if len(keysToRemove) == 0 {
					ui.Muted("Cancelled.")
					return nil
				}
			} else {
				return fmt.Errorf("at least one variable key is required")
			}

			service := compose.Services[serviceName]
			portRemoved := false
			for _, key := range keysToRemove {
				delete(values, key)
				if key == "PORT" {
					portRemoved = true
				}
			}
			if err := envfile.Write(envPath, values); err != nil {
				return err
			}

			if portRemoved {
				if domains, _ := caddy.ReadDomains(projectName, serviceName); len(domains) > 0 {
					ui.Warn("Removed PORT, but a domain is still attached. Update it with: foundation env set " + serviceName + " PORT=<port>")
				} else {
					delete(service.Labels, docker.LabelPort)
					if err := docker.SaveCompose(projectName, compose); err != nil {
						return err
					}
				}
			}

			ui.Step(fmt.Sprintf("Rolling out %s...", serviceName))
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Removed %d variable(s) from %s/%s", len(keysToRemove), projectName, serviceName))
			return nil
		},
	}
}
