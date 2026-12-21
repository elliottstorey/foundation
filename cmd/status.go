package cmd

import (
	"fmt"
	"strings"

	"github.com/elliottstorey/foundation/internal/caddy"
	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/sys"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check server health, projects, and services",
		RunE: func(cmd *cobra.Command, args []string) error {
			metrics := sys.ReadMetrics()
			ui.Heading(metrics.Hostname)
			ui.Muted(fmt.Sprintf("CPU %.1f%%   ·   RAM %.1f / %.1f GB   ·   Disk %.1f / %.1f GB",
				metrics.CPUPercent,
				metrics.MemUsedGB, metrics.MemTotalGB,
				metrics.DiskUsedGB, metrics.DiskTotalGB,
			))
			fmt.Println()

			projects, err := paths.ListProjects()
			if err != nil {
				return err
			}
			if len(projects) == 0 {
				ui.Muted("No projects yet. Create one with: foundation project create <name>")
				return nil
			}

			var rows [][]string
			for _, projectName := range projects {
				compose, err := docker.LoadCompose(projectName)
				if err != nil {
					rows = append(rows, []string{projectName, "-", ui.StatusText("error"), "-"})
					continue
				}
				serviceNames := compose.ServiceNames()
				if len(serviceNames) == 0 {
					rows = append(rows, []string{projectName, "-", ui.StatusText("empty"), "-"})
					continue
				}
				for _, serviceName := range serviceNames {
					status := docker.ServiceStatus(projectName, serviceName)
					domains, _ := caddy.ReadDomains(projectName, serviceName)
					domainText := "-"
					if len(domains) > 0 {
						domainText = strings.Join(domains, ", ")
					}
					rows = append(rows, []string{projectName, serviceName, ui.StatusText(status), domainText})
				}
			}

			ui.PrintTable([]string{"project", "service", "status", "domains"}, rows)
			return nil
		},
	}
}
