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
)

type ImageInfo struct {
	ID      string
	Volumes []string
	Port    int
}

type ContainerState struct {
	ID     string
	Status string
	Health string
}

func PullImage(image string) error {
	return runStreaming("docker", "pull", image)
}

func PullImageQuiet(image string) error {
	_, err := runOutput("docker", "pull", "--quiet", image)
	return err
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
		return ImageInfo{}, fmt.Errorf("failed to inspect image %s", image)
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

	if len(service.Volumes) > 0 || len(existingIDs) == 0 {
		return runStreaming("docker", "compose", "-f", composePath, "up", "-d", "--force-recreate", "--no-deps", serviceName)
	}

	if err := runStreaming("docker", "compose", "-f", composePath, "up", "-d", "--scale", serviceName+"=2", "--no-recreate", "--no-deps", serviceName); err != nil {
		return err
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
	for _, id := range updatedIDs {
		if !existingSet[id] {
			newIDs = append(newIDs, id)
		}
	}

	for _, newID := range newIDs {
		if err := waitForReady(newID, service.Port(), 60*time.Second); err != nil {
			for _, failedID := range newIDs {
				_, _ = runOutput("docker", "stop", "-t", "5", failedID)
				_, _ = runOutput("docker", "rm", failedID)
			}
			return fmt.Errorf("new container failed readiness check (kept old container running): %w", err)
		}
	}

	for _, oldID := range existingIDs {
		_, _ = runOutput("docker", "stop", "-t", "10", oldID)
		_, _ = runOutput("docker", "rm", oldID)
	}
	return nil
}

func Restart(projectName string, serviceName string) error {
	return runStreaming("docker", "compose", "-f", paths.ProjectCompose(projectName), "restart", serviceName)
}

func Logs(projectName string, serviceName string) error {
	return runStreaming("docker", "compose", "-f", paths.ProjectCompose(projectName), "logs", "-f", "--tail", "100", serviceName)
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
	return runStreaming("docker", "compose", "-f", paths.ProjectCompose(projectName), "down")
}

func RemoveServiceContainer(projectName string, serviceName string) error {
	composePath := paths.ProjectCompose(projectName)
	return runStreaming("docker", "compose", "-f", composePath, "rm", "-s", "-f", serviceName)
}

func RemoveVolume(volumeName string) error {
	_, err := runOutput("docker", "volume", "rm", volumeName)
	return err
}

func ServiceStatus(projectName string, serviceName string) string {
	ids, err := serviceContainerIDs(paths.ProjectCompose(projectName), serviceName)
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
			return fmt.Errorf("container exited during startup")
		}
		if health == "healthy" {
			return nil
		}
		if health == "unhealthy" {
			return fmt.Errorf("container reported unhealthy")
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
	return fmt.Errorf("timed out after %s waiting for container to become ready", timeout)
}

func runStreaming(name string, args ...string) error {
	command := exec.Command(name, args...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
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
