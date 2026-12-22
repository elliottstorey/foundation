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

			projects, err := paths.ListProjects()
			if err != nil {
				return err
			}
			if len(projects) == 0 {
				fmt.Println()
				ui.Muted("No projects yet. Create one with: foundation project create <name>")
				return nil
			}

			for _, projectName := range projects {
				fmt.Println()
				compose, err := docker.LoadCompose(projectName)
				if err != nil {
					fmt.Printf("%s   %s\n", ui.SectionStyle.Render(projectName), ui.StatusText("error"))
					continue
				}

				serviceNames := compose.ServiceNames()
				runningCount := 0
				type serviceRow struct {
					name    string
					status  string
					domains string
				}
				var rows []serviceRow
				nameWidth := 0
				for _, serviceName := range serviceNames {
					status := docker.ServiceStatus(projectName, serviceName)
					if status == "running" || status == "healthy" {
						runningCount++
					}
					domains, _ := caddy.ReadDomains(projectName, serviceName)
					rows = append(rows, serviceRow{
						name:    serviceName,
						status:  ui.StatusText(status),
						domains: strings.Join(domains, ", "),
					})
					if len(serviceName) > nameWidth {
						nameWidth = len(serviceName)
					}
				}

				statusWidth := 0
				for _, row := range rows {
					if width := ui.VisibleWidth(row.status); width > statusWidth {
						statusWidth = width
					}
				}
				fmt.Printf("%s   %s\n", ui.SectionStyle.Render(projectName), ui.RatioText(runningCount, len(serviceNames)))
				for _, row := range rows {
					paddedStatus := ui.PadRight(row.status, statusWidth)
					if row.domains != "" {
						fmt.Printf("  %-*s   %s   %s\n", nameWidth, row.name, paddedStatus, ui.MutedString(row.domains))
					} else {
						fmt.Printf("  %-*s   %s\n", nameWidth, row.name, paddedStatus)
					}
				}
			}
			return nil
		},
	}
}
