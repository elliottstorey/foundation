package docker

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
	"gopkg.in/yaml.v3"
)

const (
	LabelSource  = "foundation.source"
	LabelBranch  = "foundation.branch"
	LabelPort    = "foundation.port"
	LabelSHA     = "foundation.sha"
	LabelBuilder = "foundation.builder"
)

type ComposeFile struct {
	Services map[string]*ServiceConfig `yaml:"services,omitempty"`
	Volumes  map[string]any            `yaml:"volumes,omitempty"`
	Networks map[string]NetworkDef     `yaml:"networks,omitempty"`
}

type ServiceConfig struct {
	Image    string                    `yaml:"image"`
	Restart  string                    `yaml:"restart,omitempty"`
	EnvFile  []string                  `yaml:"env_file,omitempty"`
	Volumes  []string                  `yaml:"volumes,omitempty"`
	Labels   map[string]string         `yaml:"labels,omitempty"`
	Networks map[string]ServiceNetwork `yaml:"networks,omitempty"`
}

type ServiceNetwork struct {
	Aliases []string `yaml:"aliases,omitempty"`
}

type NetworkDef struct {
	External bool `yaml:"external,omitempty"`
}

type VolumeMount struct {
	Name          string
	ContainerPath string
}

func NewEmptyCompose() *ComposeFile {
	return &ComposeFile{
		Services: make(map[string]*ServiceConfig),
		Volumes:  make(map[string]any),
		Networks: map[string]NetworkDef{
			"internal": {},
		},
	}
}

func LoadCompose(projectName string) (*ComposeFile, error) {
	filePath := paths.ProjectCompose(projectName)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	var compose ComposeFile
	if err := yaml.Unmarshal(data, &compose); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", filePath, err)
	}
	if compose.Services == nil {
		compose.Services = make(map[string]*ServiceConfig)
	}
	if compose.Volumes == nil {
		compose.Volumes = make(map[string]any)
	}
	if compose.Networks == nil {
		compose.Networks = map[string]NetworkDef{"internal": {}}
	}
	return &compose, nil
}

func SaveCompose(projectName string, compose *ComposeFile) error {
	if err := os.MkdirAll(paths.ProjectDir(projectName), 0755); err != nil {
		return err
	}
	data, err := yaml.Marshal(compose)
	if err != nil {
		return err
	}
	return os.WriteFile(paths.ProjectCompose(projectName), data, 0644)
}

func (compose *ComposeFile) ServiceNames() []string {
	names := make([]string, 0, len(compose.Services))
	for name := range compose.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (compose *ComposeFile) EnsureExternalNetwork(serviceName string, projectName string) {
	service := compose.Services[serviceName]
	if service.Networks == nil {
		service.Networks = make(map[string]ServiceNetwork)
	}
	service.Networks["internal"] = ServiceNetwork{}
	service.Networks[paths.NetworkName] = ServiceNetwork{
		Aliases: []string{paths.ServiceAlias(projectName, serviceName)},
	}
	compose.Networks[paths.NetworkName] = NetworkDef{External: true}
}

func (compose *ComposeFile) RemoveExternalNetwork(serviceName string) {
	service := compose.Services[serviceName]
	if service != nil {
		delete(service.Networks, paths.NetworkName)
	}
	for _, other := range compose.Services {
		if _, attached := other.Networks[paths.NetworkName]; attached {
			return
		}
	}
	delete(compose.Networks, paths.NetworkName)
}

func (service *ServiceConfig) Port() int {
	raw := service.Labels[LabelPort]
	port, err := strconv.Atoi(raw)
	if err != nil || port <= 0 {
		return 0
	}
	return port
}

func (service *ServiceConfig) SetPort(port int) {
	if service.Labels == nil {
		service.Labels = make(map[string]string)
	}
	service.Labels[LabelPort] = strconv.Itoa(port)
}

func (service *ServiceConfig) VolumeMounts() []VolumeMount {
	var mounts []VolumeMount
	for _, entry := range service.Volumes {
		name, containerPath, found := strings.Cut(entry, ":")
		if !found {
			continue
		}
		mounts = append(mounts, VolumeMount{Name: name, ContainerPath: containerPath})
	}
	return mounts
}
