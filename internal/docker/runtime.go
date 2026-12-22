package docker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
)

type ImageInfo struct {
	ID      string
	Volumes []string
	Port    int
}

func PullImage(image string) error {
	if output, err := runCombined("docker", "pull", image); err != nil {
		return ui.NewDetailedError(
			fmt.Sprintf("Couldn't pull %s", image),
			"Check that the image name and tag exist.",
			output,
		)
	}
	return nil
}

func PullImageQuiet(image string) error {
	if output, err := runCombined("docker", "pull", "--quiet", image); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't check updates for %s", image), "", output)
	}
	return nil
}

func InspectImage(image string) (ImageInfo, error) {
	raw, err := runOutput("docker", "image", "inspect", image)
	if err != nil {
		return ImageInfo{}, err
	}

	var parsed []struct {
		ID     string `json:"Id"`
		Config struct {
			Volumes      map[string]any `json:"Volumes"`
			ExposedPorts map[string]any `json:"ExposedPorts"`
		} `json:"Config"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) == 0 {
		return ImageInfo{}, fmt.Errorf("couldn't inspect image %s", image)
	}

	var volumes []string
	for path := range parsed[0].Config.Volumes {
		volumes = append(volumes, path)
	}
	sort.Strings(volumes)

	var ports []int
	for spec := range parsed[0].Config.ExposedPorts {
		portPart, protocol, found := strings.Cut(spec, "/")
		if found && protocol != "tcp" {
			continue
		}
		if port, err := strconv.Atoi(portPart); err == nil && port > 0 {
			ports = append(ports, port)
		}
	}
	sort.Ints(ports)

	info := ImageInfo{
		ID:      parsed[0].ID,
		Volumes: volumes,
	}
	if len(ports) > 0 {
		info.Port = ports[0]
	}
	return info, nil
}

func Rollout(projectName string, serviceName string, service *ServiceConfig) error {
	composePath := paths.ProjectCompose(projectName)
	existingIDs, _ := serviceContainerIDs(composePath, serviceName)

	canZeroDowntime := len(service.Volumes) == 0 && len(existingIDs) > 0 && isContainerStable(existingIDs[0])
	if !canZeroDowntime {
		if output, err := runCombined("docker", "compose", "-f", composePath, "up", "-d", "--force-recreate", "--no-deps", serviceName); err != nil {
			return ui.NewDetailedError(fmt.Sprintf("Couldn't start %s", serviceName), "", output)
		}
		startedIDs, _ := serviceAllContainerIDs(composePath, serviceName)
		if len(startedIDs) == 0 {
			return ui.NewDetailedError(fmt.Sprintf("%s failed to start", serviceName), "", "")
		}
		if err := waitForReady(startedIDs[0], service.Port(), 60*time.Second); err != nil {
			logs := containerLogs(startedIDs[0], 25)
			return ui.NewDetailedError(
				fmt.Sprintf("%s failed to start", serviceName),
				err.Error(),
				logs,
			)
		}
		return nil
	}

	if output, err := runCombined("docker", "compose", "-f", composePath, "up", "-d", "--scale", serviceName+"=2", "--no-recreate", "--no-deps", serviceName); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't roll out %s", serviceName), "", output)
	}

	updatedIDs, err := serviceContainerIDs(composePath, serviceName)
	if err != nil {
		return err
	}

	existingSet := make(map[string]bool, len(existingIDs))
	for _, id := range existingIDs {
		existingSet[id] = true
	}

	var newIDs []string
	var survivingOldIDs []string
	for _, id := range updatedIDs {
		if existingSet[id] {
			survivingOldIDs = append(survivingOldIDs, id)
		} else {
			newIDs = append(newIDs, id)
		}
	}

	for _, newID := range newIDs {
		if err := waitForReady(newID, service.Port(), 60*time.Second); err != nil {
			logs := containerLogs(newID, 25)
			if len(survivingOldIDs) > 0 {
				for _, failedID := range newIDs {
					_, _ = runOutput("docker", "stop", "-t", "5", failedID)
					_, _ = runOutput("docker", "rm", failedID)
				}
				return ui.NewDetailedError(
					fmt.Sprintf("New version of %s failed to start", serviceName),
					fmt.Sprintf("Kept the previous version running (%s).", err.Error()),
					logs,
				)
			}
			return ui.NewDetailedError(
				fmt.Sprintf("%s failed to start", serviceName),
				err.Error(),
				logs,
			)
		}
	}

	for _, oldID := range survivingOldIDs {
		_, _ = runOutput("docker", "stop", "-t", "10", oldID)
		_, _ = runOutput("docker", "rm", oldID)
	}
	return nil
}

func isContainerStable(containerID string) bool {
	raw, err := runOutput("docker", "inspect", "--format", "{{.State.Running}}|{{.State.Restarting}}|{{.RestartCount}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}", containerID)
	if err != nil {
		return false
	}
	parts := strings.SplitN(raw, "|", 4)
	if len(parts) < 3 {
		return false
	}
	running := parts[0] == "true"
	restarting := parts[1] == "true"
	restartCount, _ := strconv.Atoi(parts[2])
	health := ""
	if len(parts) == 4 {
		health = strings.TrimSpace(parts[3])
	}
	if !running || restarting || restartCount > 0 {
		return false
	}
	return health == "" || health == "healthy"
}

func Restart(projectName string, serviceName string, service *ServiceConfig) error {
	composePath := paths.ProjectCompose(projectName)
	allIDs, _ := serviceAllContainerIDs(composePath, serviceName)
	if len(allIDs) == 0 {
		return Rollout(projectName, serviceName, service)
	}

	if output, err := runCombined("docker", "compose", "-f", composePath, "restart", serviceName); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't restart %s", serviceName), "", output)
	}
	if err := waitForReady(allIDs[0], service.Port(), 60*time.Second); err != nil {
		return ui.NewDetailedError(
			fmt.Sprintf("%s failed to start", serviceName),
			err.Error(),
			containerLogs(allIDs[0], 25),
		)
	}
	return nil
}

func Logs(projectName string, serviceName string) error {
	composePath := paths.ProjectCompose(projectName)
	allIDs, _ := serviceAllContainerIDs(composePath, serviceName)
	if len(allIDs) == 0 {
		return ui.NewDetailedError(
			fmt.Sprintf("No container found for %s", serviceName),
			fmt.Sprintf("Start it with: foundation restart %s", serviceName),
			"",
		)
	}

	status := ServiceStatus(projectName, serviceName)
	if status != "running" && status != "healthy" && status != "starting" && status != "restarting" {
		output, _ := runCombined("docker", "compose", "-f", composePath, "logs", "--tail", "100", serviceName)
		if output != "" {
			fmt.Println(output)
		} else {
			ui.Muted(fmt.Sprintf("No logs recorded for %s.", serviceName))
		}
		fmt.Println()
		ui.Muted(fmt.Sprintf("Service is %s. Start it with: foundation restart %s", status, serviceName))
		return nil
	}

	command := exec.Command("docker", "compose", "-f", composePath, "logs", "-f", "--tail", "100", serviceName)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func Exec(projectName string, serviceName string, commandArgs []string) error {
	if len(commandArgs) == 0 {
		commandArgs = []string{"/bin/sh"}
	}
	args := []string{"compose", "-f", paths.ProjectCompose(projectName), "exec", serviceName}
	args = append(args, commandArgs...)

	command := exec.Command("docker", args...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func StopProject(projectName string) error {
	if output, err := runCombined("docker", "compose", "-f", paths.ProjectCompose(projectName), "down"); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't stop project %s", projectName), "", output)
	}
	return nil
}

func RemoveServiceContainer(projectName string, serviceName string) error {
	if output, err := runCombined("docker", "compose", "-f", paths.ProjectCompose(projectName), "rm", "-s", "-f", serviceName); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't stop %s", serviceName), "", output)
	}
	return nil
}

func RemoveVolume(volumeName string) error {
	if output, err := runCombined("docker", "volume", "rm", volumeName); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't delete volume %s", volumeName), "", output)
	}
	return nil
}

func TagImage(source string, target string) error {
	if output, err := runCombined("docker", "tag", source, target); err != nil {
		return ui.NewDetailedError(fmt.Sprintf("Couldn't retag image %s", source), "", output)
	}
	return nil
}

func ServiceStatus(projectName string, serviceName string) string {
	ids, err := serviceAllContainerIDs(paths.ProjectCompose(projectName), serviceName)
	if err != nil || len(ids) == 0 {
		return "stopped"
	}

	raw, err := runOutput("docker", "inspect", "--format", "{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}", ids[0])
	if err != nil {
		return "unknown"
	}
	status, health, _ := strings.Cut(raw, "|")
	if health != "" {
		return health
	}
	return status
}

func HasRunningContainer(projectName string, serviceName string) bool {
	ids, err := serviceContainerIDs(paths.ProjectCompose(projectName), serviceName)
	return err == nil && len(ids) > 0
}

func RunningImageID(projectName string, serviceName string) (string, error) {
	ids, err := serviceContainerIDs(paths.ProjectCompose(projectName), serviceName)
	if err != nil || len(ids) == 0 {
		return "", nil
	}
	return runOutput("docker", "inspect", "--format", "{{.Image}}", ids[0])
}

func serviceContainerIDs(composePath string, serviceName string) ([]string, error) {
	raw, err := runOutput("docker", "compose", "-f", composePath, "ps", "-q", serviceName)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	return strings.Fields(raw), nil
}

func serviceAllContainerIDs(composePath string, serviceName string) ([]string, error) {
	raw, err := runOutput("docker", "compose", "-f", composePath, "ps", "-a", "-q", serviceName)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, nil
	}
	return strings.Fields(raw), nil
}

func containerLogs(containerID string, tail int) string {
	output, _ := runCombined("docker", "logs", "--tail", strconv.Itoa(tail), containerID)
	return output
}

func waitForReady(containerID string, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	runningSince := time.Time{}

	for time.Now().Before(deadline) {
		raw, err := runOutput("docker", "inspect", "--format", "{{.State.Running}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}|{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", containerID)
		if err != nil {
			return err
		}
		parts := strings.SplitN(raw, "|", 3)
		running := len(parts) > 0 && parts[0] == "true"
		health := ""
		if len(parts) > 1 {
			health = strings.TrimSpace(parts[1])
		}
		ipList := ""
		if len(parts) > 2 {
			ipList = strings.TrimSpace(parts[2])
		}

		if !running {
			return fmt.Errorf("It exited during startup.")
		}
		if health == "healthy" {
			return nil
		}
		if health == "unhealthy" {
			return fmt.Errorf("Its health check failed.")
		}
		if health == "" {
			if port > 0 && ipList != "" {
				for _, ip := range strings.Fields(ipList) {
					conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), time.Second)
					if err == nil {
						_ = conn.Close()
						return nil
					}
				}
			} else {
				if runningSince.IsZero() {
					runningSince = time.Now()
				}
				if time.Since(runningSince) >= 2*time.Second {
					return nil
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("Timed out waiting for it to respond on port %d.", port)
}

func runOutput(name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("%s", message)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func runCombined(name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}
