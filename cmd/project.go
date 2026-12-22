package cmd

import (
	"fmt"
	"os"

	"github.com/elliottstorey/foundation/internal/caddy"
	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newProjectCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "project",
		Short: "Manage projects",
	}
	command.AddCommand(
		newProjectListCmd(),
		newProjectCreateCmd(),
		newProjectRemoveCmd(),
	)
	return command
}

func newProjectListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List all projects",
		RunE: func(cmd *cobra.Command, args []string) error {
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
					rows = append(rows, []string{projectName, ui.StatusText("error")})
					continue
				}
				serviceNames := compose.ServiceNames()
				healthyCount := 0
				for _, serviceName := range serviceNames {
					status := docker.ServiceStatus(projectName, serviceName)
					if status == "running" || status == "healthy" {
						healthyCount++
					}
				}
				rows = append(rows, []string{projectName, fmt.Sprintf("%d/%d running", healthyCount, len(serviceNames))})
			}

			ui.PrintTable([]string{"project", "services"}, rows)
			return nil
		},
	}
}

func newProjectCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create [project]",
		Short: "Create a new project",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var projectName string
			if len(args) > 0 {
				projectName = args[0]
			} else if ui.IsInteractive() {
				var err error
				projectName, err = ui.PromptInput("Project name", "myapp", "")
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("project name is required")
			}

			if err := paths.ValidateName("project", projectName); err != nil {
				return err
			}
			if paths.ProjectExists(projectName) {
				return fmt.Errorf("project %q already exists", projectName)
			}
			if err := docker.SaveCompose(projectName, docker.NewEmptyCompose()); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Created project %q", projectName))
			return nil
		},
	}
}

func newProjectRemoveCmd() *cobra.Command {
	var skipConfirm bool

	command := &cobra.Command{
		Use:   "rm [project]",
		Short: "Remove a project and its services",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectName, err := resolveProjectFromArg(args)
			if err != nil {
				return err
			}

			confirmed, err := confirmOrYes(fmt.Sprintf("Remove project %q and stop all its services?", projectName), skipConfirm)
			if err != nil {
				return err
			}
			if !confirmed {
				ui.Muted("Cancelled.")
				return nil
			}

			ui.Step(fmt.Sprintf("Removing project %q...", projectName))
			compose, _ := docker.LoadCompose(projectName)
			var volumeNames []string
			if compose != nil {
				for _, serviceName := range compose.ServiceNames() {
					_ = caddy.RemoveSite(projectName, serviceName)
				}
				for volumeName := range compose.Volumes {
					volumeNames = append(volumeNames, volumeName)
				}
			}

			if err := docker.StopProject(projectName); err != nil {
				ui.Warn(err.Error())
			}
			if err := caddy.ValidateAndReload(); err != nil {
				ui.Warn(err.Error())
			}
			if err := os.RemoveAll(paths.ProjectDir(projectName)); err != nil {
				return err
			}

			if len(volumeNames) > 0 && ui.IsInteractive() && !skipConfirm {
				deleteVolumes, err := ui.PromptConfirm(fmt.Sprintf("Also delete %d persistent volume(s) for %q?", len(volumeNames), projectName), false)
				if err == nil && deleteVolumes {
					for _, volumeName := range volumeNames {
						if err := docker.RemoveVolume(volumeName); err != nil {
							ui.Warn(fmt.Sprintf("Couldn't remove volume %s", volumeName))
						}
					}
				}
			}

			ui.Success(fmt.Sprintf("Removed project %q", projectName))
			return nil
		},
	}

	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip confirmation prompt (keeps volumes)")
	return command
}

func resolveProjectFromArg(args []string) (string, error) {
	if len(args) > 0 {
		projectName := args[0]
		if !paths.ProjectExists(projectName) {
			return "", fmt.Errorf("project %q does not exist", projectName)
		}
		return projectName, nil
	}
	projects, err := paths.ListProjects()
	if err != nil {
		return "", err
	}
	if len(projects) == 0 {
		return "", fmt.Errorf("no projects yet")
	}
	if !ui.IsInteractive() {
		return "", fmt.Errorf("project name is required")
	}
	return ui.PromptSelect("Which project?", projects)
}
