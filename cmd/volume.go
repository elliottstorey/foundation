package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newVolumeCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "volume",
		Short: "Manage persistent volumes",
	}
	command.AddCommand(
		newVolumeListCmd(),
		newVolumeAddCmd(),
		newVolumeRemoveCmd(),
	)
	return command
}

func newVolumeListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls [service]",
		Short: "List persistent volumes for a service",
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

			mounts := compose.Services[serviceName].VolumeMounts()
			if len(mounts) == 0 {
				ui.Muted(fmt.Sprintf("No persistent volumes on %s/%s.", projectName, serviceName))
				return nil
			}
			var rows [][]string
			for _, mount := range mounts {
				rows = append(rows, []string{mount.Name, mount.ContainerPath})
			}
			ui.PrintTable([]string{"volume", "path"}, rows)
			return nil
		},
	}
}

func newVolumeAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add [service] [path]",
		Short: "Attach persistent storage at a path",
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

			var containerPath string
			if len(args) > 1 {
				containerPath = args[1]
			} else if ui.IsInteractive() {
				containerPath, err = ui.PromptInput("Persistent storage path", "/data", "")
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("storage path is required")
			}
			if containerPath == "" {
				return fmt.Errorf("storage path is required")
			}
			if !strings.HasPrefix(containerPath, "/") {
				return fmt.Errorf("storage path %q must be absolute (e.g. /data)", containerPath)
			}

			service := compose.Services[serviceName]
			for _, mount := range service.VolumeMounts() {
				if mount.ContainerPath == containerPath {
					return fmt.Errorf("path %q is already mounted on %s/%s", containerPath, projectName, serviceName)
				}
			}

			ui.Step(fmt.Sprintf("Attaching %s to %s...", containerPath, serviceName))
			volumeName := paths.SanitizeVolumeName(projectName, serviceName, containerPath)
			compose.Volumes[volumeName] = nil
			service.Volumes = append(service.Volumes, fmt.Sprintf("%s:%s", volumeName, containerPath))
			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				return err
			}

			ui.Success(fmt.Sprintf("Attached %s on %s/%s", containerPath, projectName, serviceName))
			return nil
		},
	}
}

func newVolumeRemoveCmd() *cobra.Command {
	var skipConfirm bool

	command := &cobra.Command{
		Use:   "rm [service] [path]",
		Short: "Detach persistent storage from a service",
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

			service := compose.Services[serviceName]
			mounts := service.VolumeMounts()
			if len(mounts) == 0 {
				ui.Muted(fmt.Sprintf("No persistent volumes on %s/%s.", projectName, serviceName))
				return nil
			}

			var containerPath string
			if len(args) > 1 {
				containerPath = args[1]
			} else if ui.IsInteractive() {
				var options []string
				for _, mount := range mounts {
					options = append(options, mount.ContainerPath)
				}
				containerPath, err = ui.PromptSelect("Which path?", options)
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("storage path is required")
			}

			targetIndex := -1
			for index, mount := range mounts {
				if mount.ContainerPath == containerPath {
					targetIndex = index
					break
				}
			}
			if targetIndex < 0 {
				return fmt.Errorf("storage path %q not found on %s/%s", containerPath, projectName, serviceName)
			}

			ui.Step(fmt.Sprintf("Detaching %s from %s...", containerPath, serviceName))
			volumeName := mounts[targetIndex].Name
			entry := fmt.Sprintf("%s:%s", volumeName, containerPath)
			service.Volumes = slices.DeleteFunc(service.Volumes, func(item string) bool {
				return item == entry
			})
			delete(compose.Volumes, volumeName)

			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				return err
			}

			if ui.IsInteractive() && !skipConfirm {
				deleteVolume, err := ui.PromptConfirm(fmt.Sprintf("Also delete persistent volume %q permanently?", volumeName), false)
				if err == nil && deleteVolume {
					if err := docker.RemoveVolume(volumeName); err != nil {
						return err
					}
				}
			}

			ui.Success(fmt.Sprintf("Detached %s from %s/%s", containerPath, projectName, serviceName))
			return nil
		},
	}

	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip volume deletion prompt")
	return command
}
