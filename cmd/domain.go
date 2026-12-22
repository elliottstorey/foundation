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
		newDomainRedirectCmd(),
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

func validateDomainHost(host string) error {
	if host == "" {
		return fmt.Errorf("domain host is required")
	}
	if strings.ContainsAny(host, " \t\n/") {
		return fmt.Errorf("invalid domain %q: expected a hostname like api.example.com", host)
	}
	return nil
}

func newDomainListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls [service]",
		Short: "List domains and redirects for a service",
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

			entries, err := caddy.ReadEntries(projectName, serviceName)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				ui.Muted(fmt.Sprintf("No domains configured for %s/%s.", projectName, serviceName))
				return nil
			}
			var rows [][]string
			service := compose.Services[serviceName]
			for _, entry := range entries {
				if entry.RedirectTo != "" {
					rows = append(rows, []string{entry.Host, ui.MutedString("redirect → " + entry.RedirectTo)})
				} else {
					rows = append(rows, []string{entry.Host, ui.MutedString(fmt.Sprintf("port %d", service.Port()))})
				}
			}
			ui.PrintTable([]string{"domain", "target"}, rows)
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
			if err := validateDomainHost(host); err != nil {
				return err
			}

			service := compose.Services[serviceName]
			port := service.Port()
			if port == 0 {
				return fmt.Errorf("service %s/%s has no port set (run: foundation env set %s PORT=<port>)", projectName, serviceName, serviceName)
			}

			entries, err := caddy.ReadEntries(projectName, serviceName)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if entry.Host == host {
					ui.Muted(fmt.Sprintf("%s is already configured on %s/%s.", host, projectName, serviceName))
					return nil
				}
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

			previousEntries := slices.Clone(entries)
			entries = append(entries, caddy.DomainEntry{Host: host})
			if err := caddy.WriteEntries(projectName, serviceName, entries, port); err != nil {
				if !alreadyAttached {
					compose.RemoveExternalNetwork(serviceName)
					_ = docker.SaveCompose(projectName, compose)
				}
				return err
			}
			if err := caddy.ValidateAndReload(); err != nil {
				_ = caddy.WriteEntries(projectName, serviceName, previousEntries, port)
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

func newDomainRedirectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "redirect [service] [from] [to]",
		Short: "Redirect one domain permanently to another",
		Args:  cobra.MaximumNArgs(3),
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

			var fromHost string
			if len(args) > 1 {
				fromHost = args[1]
			} else if ui.IsInteractive() {
				fromHost, err = ui.PromptInput("Redirect from", "www.example.com", "")
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("source domain is required")
			}
			fromHost = normalizeDomainHost(fromHost)
			if err := validateDomainHost(fromHost); err != nil {
				return err
			}

			var toHost string
			if len(args) > 2 {
				toHost = args[2]
			} else if ui.IsInteractive() {
				defaultTarget := ""
				if entries, _ := caddy.ReadEntries(projectName, serviceName); len(entries) > 0 {
					for _, entry := range entries {
						if entry.RedirectTo == "" {
							defaultTarget = entry.Host
							break
						}
					}
				}
				toHost, err = ui.PromptInput("Redirect to", "example.com", defaultTarget)
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("target domain is required")
			}
			toHost = normalizeDomainHost(toHost)
			if err := validateDomainHost(toHost); err != nil {
				return err
			}
			if fromHost == toHost {
				return fmt.Errorf("cannot redirect %q to itself", fromHost)
			}

			entries, err := caddy.ReadEntries(projectName, serviceName)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if entry.Host == fromHost {
					return fmt.Errorf("%q is already configured on %s/%s (remove it first with: foundation domain rm %s %s)", fromHost, projectName, serviceName, serviceName, fromHost)
				}
			}

			ui.Step(fmt.Sprintf("Adding redirect %s -> %s...", fromHost, toHost))
			service := compose.Services[serviceName]
			previousEntries := slices.Clone(entries)
			entries = append(entries, caddy.DomainEntry{Host: fromHost, RedirectTo: toHost})
			if err := caddy.WriteEntries(projectName, serviceName, entries, service.Port()); err != nil {
				return err
			}
			if err := caddy.ValidateAndReload(); err != nil {
				_ = caddy.WriteEntries(projectName, serviceName, previousEntries, service.Port())
				return err
			}

			ui.Success(fmt.Sprintf("Redirecting %s -> %s", fromHost, toHost))
			return nil
		},
	}
}

func newDomainRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm [service] [host]",
		Short: "Remove a domain or redirect from a service",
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

			entries, err := caddy.ReadEntries(projectName, serviceName)
			if err != nil {
				return err
			}
			if len(entries) == 0 {
				ui.Muted(fmt.Sprintf("No domains configured for %s/%s.", projectName, serviceName))
				return nil
			}

			var host string
			if len(args) > 1 {
				host = args[1]
			} else if ui.IsInteractive() {
				var hosts []string
				for _, entry := range entries {
					hosts = append(hosts, entry.Host)
				}
				host, err = ui.PromptSelect("Which domain?", hosts)
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("domain host is required")
			}
			host = normalizeDomainHost(host)

			index := slices.IndexFunc(entries, func(entry caddy.DomainEntry) bool {
				return entry.Host == host
			})
			if index < 0 {
				return fmt.Errorf("domain %q not found on %s/%s", host, projectName, serviceName)
			}

			ui.Step(fmt.Sprintf("Removing %s...", host))
			previousEntries := slices.Clone(entries)
			remaining := slices.Delete(entries, index, index+1)
			service := compose.Services[serviceName]
			if err := caddy.WriteEntries(projectName, serviceName, remaining, service.Port()); err != nil {
				return err
			}
			if err := caddy.ValidateAndReload(); err != nil {
				_ = caddy.WriteEntries(projectName, serviceName, previousEntries, service.Port())
				return err
			}

			if !caddy.HasProxyDomain(remaining) {
				if _, attached := service.Networks[paths.NetworkName]; attached {
					compose.RemoveExternalNetwork(serviceName)
					if err := docker.SaveCompose(projectName, compose); err != nil {
						return err
					}
					if err := docker.Rollout(projectName, serviceName, service); err != nil {
						ui.Warn(err.Error())
					}
				}
			}

			ui.Success(fmt.Sprintf("Removed %s from %s/%s", host, projectName, serviceName))
			return nil
		},
	}
}
