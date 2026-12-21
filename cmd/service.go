package cmd

import (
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

func newServiceCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "service",
		Short: "Manage services in a project",
	}
	command.AddCommand(
		newServiceListCmd(),
		newServiceAddCmd(),
		newServiceDeployCmd(),
		newServiceRestartCmd(),
		newServiceLogsCmd(),
		newServiceExecCmd(),
		newServiceRemoveCmd(),
	)
	return command
}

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
				ui.Muted(fmt.Sprintf("No services in %q yet.", projectName))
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
				source, err = ui.PromptInput("Git repo URL or container image", "https://github.com/you/app.git", "")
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
				return fmt.Errorf("service %q already exists in %q (pass an explicit name: foundation service add <name> %s)", serviceName, projectName, source)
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

			if git.IsGitSource(source) {
				repoDir := paths.ServiceRepoDir(projectName, serviceName)
				keyPath := paths.ServiceDeployKey(projectName, serviceName)
				cloneURL, err := cloneWithDeployKeyFallback(projectName, serviceName, source, branch, repoDir, keyPath)
				if err != nil {
					return err
				}
				service.Labels[docker.LabelSource] = cloneURL
				sha, err := git.CurrentSHA(repoDir)
				if err != nil {
					return err
				}
				ui.Step(fmt.Sprintf("Building %s/%s (%s)...", projectName, serviceName, sha))
				imageTag, usedRailpack, err := git.BuildImage(repoDir, projectName, serviceName, sha)
				if err != nil {
					return err
				}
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
				ui.Muted(fmt.Sprintf("Mounted volume %s -> %s", volumeName, volumePath))
			}

			if err := envfile.Write(paths.ServiceEnvFile(projectName, serviceName), envValues); err != nil {
				return err
			}
			compose.Services[serviceName] = service
			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}

			ui.Step(fmt.Sprintf("Starting %s/%s...", projectName, serviceName))
			if err := docker.Rollout(projectName, serviceName, service); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Added service %q to %q", serviceName, projectName))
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

func cloneWithDeployKeyFallback(projectName string, serviceName string, source string, branch string, repoDir string, keyPath string) (string, error) {
	ui.Step(fmt.Sprintf("Cloning %s...", source))
	err := git.Clone(source, branch, repoDir, keyPath)
	if err == nil {
		return source, nil
	}
	if !git.IsAuthError(err) {
		return "", fmt.Errorf("couldn't clone %s: %w", source, err)
	}

	sshURL, keysURL, isGitHub := git.GitHubRepoInfo(source)
	targetURL := source
	if isGitHub {
		targetURL = sshURL
	}

	publicKey, keyErr := git.GenerateDeployKey(keyPath, fmt.Sprintf("foundation-%s-%s", projectName, serviceName))
	if keyErr != nil {
		return "", keyErr
	}

	fmt.Println()
	ui.Warn("Couldn't access that repository (it may be private).")
	if keysURL != "" {
		ui.Info("Add this read-only deploy key on GitHub:")
		fmt.Printf("  %s\n\n", keysURL)
	} else {
		ui.Info("Add this read-only deploy key to your Git host:")
	}
	fmt.Printf("  %s\n\n", publicKey)

	if !ui.IsInteractive() {
		return "", fmt.Errorf("add the deploy key above, then re-run: foundation service add %s %s", serviceName, targetURL)
	}

	for {
		retry, promptErr := ui.PromptConfirm("Retry clone now?", true)
		if promptErr != nil {
			return "", promptErr
		}
		if !retry {
			return "", fmt.Errorf("cancelled")
		}
		ui.Step(fmt.Sprintf("Cloning %s...", targetURL))
		if err := git.Clone(targetURL, branch, repoDir, keyPath); err == nil {
			return targetURL, nil
		} else if git.IsAuthError(err) {
			ui.Warn("Still couldn't access the repository. Make sure the deploy key was saved, then try again.")
			continue
		} else {
			return "", fmt.Errorf("couldn't clone %s: %w", targetURL, err)
		}
	}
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
		keyPath := paths.ServiceDeployKey(projectName, serviceName)
		branch := service.Labels[docker.LabelBranch]
		changed, sha, err := git.FetchAndCheckUpdate(repoDir, branch, keyPath)
		if err != nil {
			return false, err
		}
		if !changed {
			ui.Muted(fmt.Sprintf("[%s/%s] up to date (%s)", projectName, serviceName, sha))
			return false, nil
		}
		ui.Step(fmt.Sprintf("[%s/%s] rebuilding (%s)...", projectName, serviceName, sha))
		imageTag, _, err := git.BuildImage(repoDir, projectName, serviceName, sha)
		if err != nil {
			return false, err
		}
		service.Image = imageTag
		service.Labels[docker.LabelSHA] = sha
		if err := docker.Rollout(projectName, serviceName, service); err != nil {
			return false, err
		}
		ui.Success(fmt.Sprintf("[%s/%s] deployed (%s)", projectName, serviceName, sha))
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
	ui.Step(fmt.Sprintf("[%s/%s] rolling out update...", projectName, serviceName))
	if err := docker.Rollout(projectName, serviceName, service); err != nil {
		return false, err
	}
	ui.Success(fmt.Sprintf("[%s/%s] deployed", projectName, serviceName))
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
			return docker.Restart(projectName, serviceName)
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
				ui.Info("Cancelled.")
				return nil
			}

			mounts := compose.Services[serviceName].VolumeMounts()
			_ = docker.RemoveServiceContainer(projectName, serviceName)
			_ = caddy.RemoveSite(projectName, serviceName)
			_ = caddy.ValidateAndReload()
			_ = os.Remove(paths.ServiceEnvFile(projectName, serviceName))
			_ = os.RemoveAll(paths.ServiceRepoDir(projectName, serviceName))
			keyPath := paths.ServiceDeployKey(projectName, serviceName)
			_ = os.Remove(keyPath)
			_ = os.Remove(keyPath + ".pub")

			delete(compose.Services, serviceName)
			for _, mount := range mounts {
				delete(compose.Volumes, mount.Name)
			}
			compose.RemoveExternalNetwork(serviceName)
			if err := docker.SaveCompose(projectName, compose); err != nil {
				return err
			}

			if len(mounts) > 0 && ui.IsInteractive() && !skipConfirm {
				deleteVolumes, err := ui.PromptConfirm(fmt.Sprintf("Also delete %d volume(s) for %q?", len(mounts), serviceName), false)
				if err == nil && deleteVolumes {
					for _, mount := range mounts {
						if err := docker.RemoveVolume(mount.Name); err != nil {
							ui.Warn(fmt.Sprintf("Could not remove volume %s: %v", mount.Name, err))
						}
					}
				}
			}

			ui.Success(fmt.Sprintf("Removed service %q from %q", serviceName, projectName))
			return nil
		},
	}

	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip confirmation prompt (keeps volumes)")
	return command
}
