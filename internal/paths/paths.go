package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	RootDir        = "/srv/foundation"
	ProxyDir       = "/srv/foundation/proxy"
	ProxySitesDir  = "/srv/foundation/proxy/sites"
	ProxyCaddyfile = "/srv/foundation/proxy/Caddyfile"
	ProxyCompose   = "/srv/foundation/proxy/docker-compose.yml"
	ProjectsDir    = "/srv/foundation/projects"
	LockFile       = "/srv/foundation/.deploy.lock"
	NetworkName    = "foundation-net"
	BuildkitName   = "foundation-buildkit"
)

var validNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func ServerModeExists() bool {
	info, err := os.Stat(RootDir)
	return err == nil && info.IsDir()
}

func ProjectDir(projectName string) string {
	return filepath.Join(ProjectsDir, projectName)
}

func ProjectCompose(projectName string) string {
	return filepath.Join(ProjectDir(projectName), "docker-compose.yml")
}

func ServiceEnvFile(projectName string, serviceName string) string {
	return filepath.Join(ProjectDir(projectName), ".env."+serviceName)
}

func ServiceRepoDir(projectName string, serviceName string) string {
	return filepath.Join(ProjectDir(projectName), "repos", serviceName)
}

func ServiceDeployKey(projectName string, serviceName string) string {
	return filepath.Join(ProjectDir(projectName), "keys", serviceName)
}

func ServiceAlias(projectName string, serviceName string) string {
	return fmt.Sprintf("%s-%s", projectName, serviceName)
}

func ServiceCaddyFile(projectName string, serviceName string) string {
	return filepath.Join(ProxySitesDir, ServiceAlias(projectName, serviceName)+".caddy")
}

func ProjectExists(projectName string) bool {
	info, err := os.Stat(ProjectCompose(projectName))
	return err == nil && !info.IsDir()
}

func ListProjects() ([]string, error) {
	entries, err := os.ReadDir(ProjectsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var projects []string
	for _, entry := range entries {
		if entry.IsDir() && ProjectExists(entry.Name()) {
			projects = append(projects, entry.Name())
		}
	}
	return projects, nil
}

func ValidateName(kind string, name string) error {
	if !validNamePattern.MatchString(name) {
		return fmt.Errorf("invalid %s name %q: use lowercase letters, numbers, and hyphens", kind, name)
	}
	return nil
}

func SanitizeName(raw string) string {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	var builder strings.Builder
	lastWasHyphen := false
	for _, char := range cleaned {
		isAlphanumeric := (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9')
		if isAlphanumeric {
			builder.WriteRune(char)
			lastWasHyphen = false
		} else if !lastWasHyphen && builder.Len() > 0 {
			builder.WriteByte('-')
			lastWasHyphen = true
		}
	}
	return strings.Trim(builder.String(), "-")
}

func SanitizeVolumeName(projectName string, serviceName string, containerPath string) string {
	cleaned := strings.Trim(strings.ToLower(containerPath), "/")
	replacer := strings.NewReplacer("/", "_", "-", "_", ".", "_")
	sanitizedPath := replacer.Replace(cleaned)
	if sanitizedPath == "" {
		sanitizedPath = "data"
	}
	return fmt.Sprintf("%s_%s_%s", projectName, serviceName, sanitizedPath)
}
