package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/elliottstorey/foundation/internal/caddy"
	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newDomainCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "domain",
		Short: "Manage domains and automatic HTTPS",
	}
	command.AddCommand(
		newDomainListCmd(),
		newDomainAddCmd(),
		newDomainRemoveCmd(),
	)
	return command
}

func normalizeDomainHost(raw string) string {
	host := strings.TrimSpace(strings.ToLower(raw))
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, "/")
	return host
}

func newDomainListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls [service]",
		Short: "List domains for a service",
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

			domains, err := caddy.ReadDomains(projectName, serviceName)
			if err != nil {
				return err
			}
			if len(domains) == 0 {
				ui.Muted(fmt.Sprintf("No domains configured for %s/%s.", projectName, serviceName))
				return nil
			}
			for _, domain := range domains {
				fmt.Println(domain)
			}
			return nil
		},
	}
}

func newDomainAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add [service] [host]",
		Short: "Attach a domain to a service",
		Args:  cobra.MaximumNArgs(2),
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

			var host string
			if len(args) > 1 {
				host = args[1]
			} else if ui.IsInteractive() {
				host, err = ui.PromptInput("Domain", "api.example.com", "")
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("domain host is required")
			}
			host = normalizeDomainHost(host)
			if host == "" {
				return fmt.Errorf("domain host is required")
			}
			if strings.ContainsAny(host, " \t\n/") {
				return fmt.Errorf("invalid domain %q: expected a hostname like api.example.com", host)
			}

			service := compose.Services[serviceName]
			port := service.Port()
			if port == 0 {
				return fmt.Errorf("service %s/%s has no port set (run: foundation env set %s PORT=<port>)", projectName, serviceName, serviceName)
			}

			domains, err := caddy.ReadDomains(projectName, serviceName)
			if err != nil {
				return err
			}
			if slices.Contains(domains, host) {
				ui.Muted(fmt.Sprintf("%s is already attached to %s/%s.", host, projectName, serviceName))
				return nil
			}

			ui.Step(fmt.Sprintf("Attaching %s...", host))
			_, alreadyAttached := service.Networks[paths.NetworkName]
			if !alreadyAttached {
				compose.EnsureExternalNetwork(serviceName, projectName)
				if err := docker.SaveCompose(projectName, compose); err != nil {
					return err
				}
				if err := docker.Rollout(projectName, serviceName, service); err != nil {
					compose.RemoveExternalNetwork(serviceName)
					_ = docker.SaveCompose(projectName, compose)
					return err
				}
			}

			previousDomains := slices.Clone(domains)
			domains = append(domains, host)
			if err := caddy.WriteSite(projectName, serviceName, domains, port); err != nil {
				if !alreadyAttached {
					compose.RemoveExternalNetwork(serviceName)
					_ = docker.SaveCompose(projectName, compose)
				}
				return err
			}
			if err := caddy.ValidateAndReload(); err != nil {
				_ = caddy.WriteSite(projectName, serviceName, previousDomains, port)
				if !alreadyAttached {
					compose.RemoveExternalNetwork(serviceName)
					_ = docker.SaveCompose(projectName, compose)
				}
				return err
			}

			ui.Success(fmt.Sprintf("Attached %s -> %s/%s:%d", host, projectName, serviceName, port))
			return nil
		},
	}
}

func newDomainRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm [service] [host]",
		Short: "Remove a domain from a service",
		Args:  cobra.MaximumNArgs(2),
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

			domains, err := caddy.ReadDomains(projectName, serviceName)
			if err != nil {
				return err
			}
			if len(domains) == 0 {
				ui.Muted(fmt.Sprintf("No domains configured for %s/%s.", projectName, serviceName))
				return nil
			}

			var host string
			if len(args) > 1 {
				host = args[1]
			} else if ui.IsInteractive() {
				host, err = ui.PromptSelect("Which domain?", domains)
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("domain host is required")
			}
			host = normalizeDomainHost(host)

			index := slices.Index(domains, host)
			if index < 0 {
				return fmt.Errorf("domain %q not found on %s/%s", host, projectName, serviceName)
			}

			ui.Step(fmt.Sprintf("Removing %s...", host))
			previousDomains := slices.Clone(domains)
			remaining := slices.Delete(domains, index, index+1)
			service := compose.Services[serviceName]
			if err := caddy.WriteSite(projectName, serviceName, remaining, service.Port()); err != nil {
				return err
			}
			if err := caddy.ValidateAndReload(); err != nil {
				_ = caddy.WriteSite(projectName, serviceName, previousDomains, service.Port())
				return err
			}

			if len(remaining) == 0 {
				compose.RemoveExternalNetwork(serviceName)
				if err := docker.SaveCompose(projectName, compose); err != nil {
					return err
				}
				if err := docker.Rollout(projectName, serviceName, service); err != nil {
					ui.Warn(err.Error())
				}
			}

			ui.Success(fmt.Sprintf("Removed %s from %s/%s", host, projectName, serviceName))
			return nil
		},
	}
}
