package cmd

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/elliottstorey/foundation/internal/caddy"
	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/envfile"
	"github.com/elliottstorey/foundation/internal/git"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/sys"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newServiceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List services in the project",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectName, err := resolveProject()
			if err != nil {
				return err
			}
			compose, err := docker.LoadCompose(projectName)
			if err != nil {
				return err
			}
			names := compose.ServiceNames()
			if len(names) == 0 {
				ui.Muted(fmt.Sprintf("No services in %q yet. Add one with: foundation add", projectName))
				return nil
			}

			var rows [][]string
			for _, serviceName := range names {
				service := compose.Services[serviceName]
				source := service.Labels[docker.LabelSource]
				if sha := service.Labels[docker.LabelSHA]; sha != "" {
					source = fmt.Sprintf("%s (%s)", source, sha)
				}
				status := docker.ServiceStatus(projectName, serviceName)
				domains, _ := caddy.ReadDomains(projectName, serviceName)
				domainText := "-"
				if len(domains) > 0 {
					domainText = strings.Join(domains, ", ")
				}
				var mountPaths []string
				for _, mount := range service.VolumeMounts() {
					mountPaths = append(mountPaths, mount.ContainerPath)
				}
				volumeText := "-"
				if len(mountPaths) > 0 {
					volumeText = strings.Join(mountPaths, ", ")
				}
				rows = append(rows, []string{serviceName, source, ui.StatusText(status), domainText, volumeText})
			}

			ui.PrintTable([]string{"service", "source", "status", "domains", "volumes"}, rows)
			return nil
		},
	}
}

func newServiceAddCmd() *cobra.Command {
	var branch string
	var port int
	var envPairs []string
	var volumePaths []string

	command := &cobra.Command{
		Use:   "add [name] [source]",
		Short: "Add a Git repo or container image as a service",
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

			var serviceName string
			var source string
			switch len(args) {
			case 0:
				if !ui.IsInteractive() {
					return fmt.Errorf("source (Git repo URL or container image) is required")
				}
				source, err = ui.PromptInput("Git repo URL or container image", "git@github.com:you/app.git", "")
				if err != nil {
					return err
				}
				if source == "" {
					return fmt.Errorf("source is required")
				}
				inferred := git.InferServiceName(source)
				serviceName, err = ui.PromptInput("Service name", inferred, inferred)
				if err != nil {
					return err
				}
			case 1:
				source = args[0]
				serviceName = git.InferServiceName(source)
			case 2:
				serviceName = args[0]
				source = args[1]
			}

			if err := paths.ValidateName("service", serviceName); err != nil {
				return err
			}
			if _, exists := compose.Services[serviceName]; exists {
				return fmt.Errorf("service %q already exists in %q (pass an explicit name: foundation add <name> %s)", serviceName, projectName, source)
			}

			envValues := make(map[string]string)
			for _, pair := range envPairs {
				key, value, err := envfile.ParsePair(pair)
				if err != nil {
					return err
				}
				envValues[key] = value
			}

			service := &docker.ServiceConfig{
				Restart: "unless-stopped",
				EnvFile: []string{".env." + serviceName},
				Labels: map[string]string{
					docker.LabelSource: source,
				},
				Networks: map[string]docker.ServiceNetwork{
					"internal": {},
				},
			}

			detectedPort := 0
			var autoVolumes []string
			repoDir := paths.ServiceRepoDir(projectName, serviceName)
			isGit := git.IsGitSource(source)

			if isGit {
				ui.Step(fmt.Sprintf("Cloning %s...", source))
				if err := git.Clone(source, branch, repoDir); err != nil {
					_ = os.RemoveAll(repoDir)
					return err
				}
				sha, err := git.CurrentSHA(repoDir)
				if err != nil {
					_ = os.RemoveAll(repoDir)
					return err
				}
				ui.Success(fmt.Sprintf("Cloned %s (%s)", serviceName, sha))

				ui.Step(fmt.Sprintf("Building %s...", serviceName))
				imageTag, usedRailpack, err := git.BuildImage(repoDir, projectName, serviceName, sha)
				if err != nil {
					_ = os.RemoveAll(repoDir)
					return err
				}
				ui.Success(fmt.Sprintf("Built %s", serviceName))

				service.Image = imageTag
				service.Labels[docker.LabelSHA] = sha
				if branch != "" {
					service.Labels[docker.LabelBranch] = branch
				}
				if usedRailpack {
					service.Labels[docker.LabelBuilder] = "railpack"
				} else {
					service.Labels[docker.LabelBuilder] = "dockerfile"
				}
				if info, err := docker.InspectImage(imageTag); err == nil {
					detectedPort = info.Port
					autoVolumes = info.Volumes
				}
				if usedRailpack && port == 0 && detectedPort == 0 && envValues["PORT"] == "" {
					port = 3000
					envValues["PORT"] = "3000"
				}
			} else {
				ui.Step(fmt.Sprintf("Pulling %s...", source))
				if err := docker.PullImage(source); err != nil {
					return err
				}
				ui.Success(fmt.Sprintf("Pulled %s", source))

				info, err := docker.InspectImage(source)
				if err != nil {
					return err
				}
				service.Image = source
				detectedPort = info.Port
				autoVolumes = info.Volumes
			}

			resolvedPort := resolveInitialPort(port, envValues["PORT"], detectedPort)
			if resolvedPort > 0 {
				service.SetPort(resolvedPort)
			}

			mounted := make(map[string]bool)
			for _, volumePath := range append(autoVolumes, volumePaths...) {
				if volumePath == "" || mounted[volumePath] {
					continue
				}
				mounted[volumePath] = true
				volumeName := paths.SanitizeVolumeName(projectName, serviceName, volumePath)
				compose.Volumes[volumeName] = nil
				service.Volumes = append(service.Volumes, fmt.Sprintf("%s:%s", volumeName, volumePath))
				ui.Muted(fmt.Sprintf("  Persistent storage: %s", volumePath))
			}

			envPath := paths.ServiceEnvFile(projectName, serviceName)
			if err := envfile.Write(envPath, envValues); err != nil {
				if isGit {
					_ = os.RemoveAll(repoDir)
				}
				return err
			}
			compose.Services[serviceName] = service
			if err := docker.SaveCompose(projectName, compose); err != nil {
				_ = os.Remove(envPath)
				if isGit {
					_ = os.RemoveAll(repoDir)
				}
				return err
			}

			ui.Step(fmt.Sprintf("Starting %s...", serviceName))
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				nextHint := fmt.Sprintf("Kept %q so you don't have to rebuild — set env vars with `foundation env set %s KEY=VALUE` or remove with `foundation rm %s`.", serviceName, serviceName, serviceName)
				var detailed *ui.DetailedError
				if errors.As(err, &detailed) {
					if detailed.Hint != "" {
						detailed.Hint += "\n  " + nextHint
					} else {
						detailed.Hint = nextHint
					}
					return detailed
				}
				return err
			}

			if resolvedPort > 0 {
				ui.Success(fmt.Sprintf("Started %s on port %d", serviceName, resolvedPort))
			} else {
				ui.Success(fmt.Sprintf("Started %s", serviceName))
			}
			fmt.Println()
			ui.Success(fmt.Sprintf("Added %q to project %q", serviceName, projectName))
			if resolvedPort > 0 {
				fmt.Println()
				ui.Tip("attach a domain with:", fmt.Sprintf("foundation domain add %s app.example.com", serviceName))
			}
			return nil
		},
	}

	command.Flags().StringVar(&branch, "branch", "", "Git branch or ref")
	command.Flags().IntVar(&port, "port", 0, "Port the app listens on")
	command.Flags().StringArrayVarP(&envPairs, "env", "e", nil, "Environment variable (KEY=VALUE)")
	command.Flags().StringArrayVarP(&volumePaths, "volume", "v", nil, "Persistent data path")
	return command
}

func resolveInitialPort(flagPort int, envPort string, detectedPort int) int {
	if flagPort > 0 {
		return flagPort
	}
	if envPort != "" {
		if parsed, err := strconv.Atoi(envPort); err == nil && parsed > 0 {
			return parsed
		}
	}
	return detectedPort
}

func newServiceDeployCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "deploy [service]",
		Short: "Check for updates and roll out changed services",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lockFile, acquired, err := sys.AcquireDeployLock()
			if err != nil {
				return err
			}
			if !acquired {
				ui.Muted("Another deploy is already running; skipping.")
				return nil
			}
			defer sys.ReleaseDeployLock(lockFile)

			if len(args) == 0 && projectFlag == "" && inferredProject == "" {
				projects, err := paths.ListProjects()
				if err != nil {
					return err
				}
				for _, projectName := range projects {
					if err := deployProject(projectName, ""); err != nil {
						ui.Warn(fmt.Sprintf("[%s] %v", projectName, err))
					}
				}
				return nil
			}

			projectName, err := resolveProject()
			if err != nil {
				return err
			}
			targetService := ""
			if len(args) > 0 {
				targetService = args[0]
			}
			return deployProject(projectName, targetService)
		},
	}
}

func deployProject(projectName string, targetService string) error {
	compose, err := docker.LoadCompose(projectName)
	if err != nil {
		return err
	}

	var serviceNames []string
	if targetService != "" {
		if _, exists := compose.Services[targetService]; !exists {
			return fmt.Errorf("service %q not found in project %q", targetService, projectName)
		}
		serviceNames = []string{targetService}
	} else {
		serviceNames = compose.ServiceNames()
	}

	composeChanged := false
	for _, serviceName := range serviceNames {
		service := compose.Services[serviceName]
		updated, err := deployService(projectName, serviceName, service)
		if err != nil {
			if targetService != "" {
				return err
			}
			ui.Warn(fmt.Sprintf("[%s/%s] %v", projectName, serviceName, err))
			continue
		}
		if updated {
			composeChanged = true
		}
	}

	if composeChanged {
		return docker.SaveCompose(projectName, compose)
	}
	return nil
}

func deployService(projectName string, serviceName string, service *docker.ServiceConfig) (bool, error) {
	source := service.Labels[docker.LabelSource]
	if source == "" {
		return false, nil
	}

	if git.IsGitSource(source) {
		repoDir := paths.ServiceRepoDir(projectName, serviceName)
		branch := service.Labels[docker.LabelBranch]
		changed, sha, err := git.FetchAndCheckUpdate(repoDir, branch)
		if err != nil {
			return false, err
		}
		if !changed {
			if !docker.HasRunningContainer(projectName, serviceName) {
				ui.Step(fmt.Sprintf("Starting %s/%s...", projectName, serviceName))
				if err := docker.Rollout(projectName, serviceName, service); err != nil {
					return false, err
				}
				ui.Success(fmt.Sprintf("Started %s/%s (%s)", projectName, serviceName, sha))
				return false, nil
			}
			ui.Muted(fmt.Sprintf("[%s/%s] up to date (%s)", projectName, serviceName, sha))
			return false, nil
		}
		ui.Step(fmt.Sprintf("Building %s/%s (%s)...", projectName, serviceName, sha))
		imageTag, _, err := git.BuildImage(repoDir, projectName, serviceName, sha)
		if err != nil {
			return false, err
		}
		service.Image = imageTag
		service.Labels[docker.LabelSHA] = sha
		ui.Step(fmt.Sprintf("Rolling out %s/%s...", projectName, serviceName))
		if err := docker.Rollout(projectName, serviceName, service); err != nil {
			return false, err
		}
		ui.Success(fmt.Sprintf("Deployed %s/%s (%s)", projectName, serviceName, sha))
		return true, nil
	}

	runningID, _ := docker.RunningImageID(projectName, serviceName)
	if err := docker.PullImageQuiet(service.Image); err != nil {
		return false, err
	}
	pulledInfo, err := docker.InspectImage(service.Image)
	if err != nil {
		return false, err
	}
	if runningID != "" && runningID == pulledInfo.ID {
		ui.Muted(fmt.Sprintf("[%s/%s] up to date", projectName, serviceName))
		return false, nil
	}
	ui.Step(fmt.Sprintf("Rolling out %s/%s...", projectName, serviceName))
	if err := docker.Rollout(projectName, serviceName, service); err != nil {
		return false, err
	}
	ui.Success(fmt.Sprintf("Deployed %s/%s", projectName, serviceName))
	return false, nil
}

func newServiceRestartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restart [service]",
		Short: "Restart a service",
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
			ui.Step(fmt.Sprintf("Restarting %s...", serviceName))
			if err := docker.Restart(projectName, serviceName, compose.Services[serviceName]); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Restarted %s", serviceName))
			return nil
		},
	}
}

func newServiceLogsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logs [service]",
		Short: "Check live logs for a service",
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
			return docker.Logs(projectName, serviceName)
		},
	}
}

func newServiceExecCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "exec [service] [cmd...]",
		Short: "Open a shell or run a command in a service",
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
			var commandArgs []string
			if len(args) > 1 {
				commandArgs = args[1:]
			}
			return docker.Exec(projectName, serviceName, commandArgs)
		},
	}
}

func newServiceRemoveCmd() *cobra.Command {
	var skipConfirm bool

	command := &cobra.Command{
		Use:   "rm [service]",
		Short: "Remove a service from the project",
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

			confirmed, err := confirmOrYes(fmt.Sprintf("Remove service %q from %q?", serviceName, projectName), skipConfirm)
			if err != nil {
				return err
			}
			if !confirmed {
				ui.Muted("Cancelled.")
				return nil
			}

			ui.Step(fmt.Sprintf("Removing %s...", serviceName))
			mounts := compose.Services[serviceName].VolumeMounts()
			if err := docker.RemoveServiceContainer(projectName, serviceName); err != nil {
				ui.Warn(err.Error())
			}
			_ = caddy.RemoveSite(projectName, serviceName)
			if err := caddy.ValidateAndReload(); err != nil {
				ui.Warn(err.Error())
			}
			_ = os.Remove(paths.ServiceEnvFile(projectName, serviceName))
			_ = os.RemoveAll(paths.ServiceRepoDir(projectName, serviceName))

			delete(compose.Services, serviceName)
			for _, mount := range mounts {
				delete(compose.Volumes, mount.Name)
			}
			compose.RemoveExternalNetwork(serviceName)
			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}

			if len(mounts) > 0 && ui.IsInteractive() && !skipConfirm {
				deleteVolumes, err := ui.PromptConfirm(fmt.Sprintf("Also delete %d persistent volume(s) for %q?", len(mounts), serviceName), false)
				if err == nil && deleteVolumes {
					for _, mount := range mounts {
						if err := docker.RemoveVolume(mount.Name); err != nil {
							ui.Warn(fmt.Sprintf("Couldn't remove volume %s", mount.Name))
						}
					}
				}
			}

			ui.Success(fmt.Sprintf("Removed %q from project %q", serviceName, projectName))
			return nil
		},
	}

	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip confirmation prompt (keeps volumes)")
	return command
}

func newServiceRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename [old] [new]",
		Short: "Rename a service while keeping its data",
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

			oldName, err := resolveService(projectName, compose, args)
			if err != nil {
				return err
			}

			var newName string
			if len(args) > 1 {
				newName = args[1]
			} else if ui.IsInteractive() {
				newName, err = ui.PromptInput("New service name", "web", "")
				if err != nil {
					return err
				}
			} else {
				return fmt.Errorf("new service name is required")
			}

			if err := paths.ValidateName("service", newName); err != nil {
				return err
			}
			if newName == oldName {
				ui.Muted(fmt.Sprintf("%q is already named %q.", oldName, newName))
				return nil
			}
			if _, exists := compose.Services[newName]; exists {
				return fmt.Errorf("service %q already exists in project %q", newName, projectName)
			}

			service := compose.Services[oldName]
			ui.Step(fmt.Sprintf("Renaming %s to %s...", oldName, newName))

			if err := docker.RemoveServiceContainer(projectName, oldName); err != nil {
				ui.Warn(err.Error())
			}

			oldEnvPath := paths.ServiceEnvFile(projectName, oldName)
			newEnvPath := paths.ServiceEnvFile(projectName, newName)
			if _, err := os.Stat(oldEnvPath); err == nil {
				if err := os.Rename(oldEnvPath, newEnvPath); err != nil {
					return err
				}
			}
			service.EnvFile = []string{".env." + newName}

			oldRepoDir := paths.ServiceRepoDir(projectName, oldName)
			newRepoDir := paths.ServiceRepoDir(projectName, newName)
			if _, err := os.Stat(oldRepoDir); err == nil {
				if err := os.Rename(oldRepoDir, newRepoDir); err != nil {
					return err
				}
			}

			oldLatest := fmt.Sprintf("foundation-%s-%s:latest", projectName, oldName)
			if service.Image == oldLatest {
				newLatest := fmt.Sprintf("foundation-%s-%s:latest", projectName, newName)
				if err := docker.TagImage(oldLatest, newLatest); err != nil {
					return err
				}
				service.Image = newLatest
			}

			delete(compose.Services, oldName)
			compose.Services[newName] = service

			if _, attached := service.Networks[paths.NetworkName]; attached {
				compose.EnsureExternalNetwork(newName, projectName)
			}

			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}

			entries, _ := caddy.ReadEntries(projectName, oldName)
			if len(entries) > 0 {
				if err := caddy.RemoveSite(projectName, oldName); err != nil {
					return err
				}
				if err := caddy.WriteEntries(projectName, newName, entries, service.Port()); err != nil {
					return err
				}
				if err := caddy.ValidateAndReload(); err != nil {
					return err
				}
			}

			ui.Step(fmt.Sprintf("Starting %s...", newName))
			if err := docker.Rollout(projectName, newName, service); err != nil {
				return err
			}

			ui.Success(fmt.Sprintf("Renamed %q to %q", oldName, newName))
			if len(compose.Services) > 1 {
				fmt.Println()
				ui.Tip("if other services connect to this one, update their hostname:", fmt.Sprintf("%s → %s", oldName, newName))
			}
			return nil
		},
	}
}
