package caddy

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
)

func ReadDomains(projectName string, serviceName string) ([]string, error) {
	content, err := os.ReadFile(paths.ServiceCaddyFile(projectName, serviceName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var domains []string
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, "{") && !strings.HasPrefix(trimmed, "reverse_proxy") {
			host := strings.TrimSpace(strings.TrimSuffix(trimmed, "{"))
			if host != "" {
				domains = append(domains, host)
			}
		}
	}
	return domains, nil
}

func WriteSite(projectName string, serviceName string, domains []string, port int) error {
	filePath := paths.ServiceCaddyFile(projectName, serviceName)
	if len(domains) == 0 {
		err := os.Remove(filePath)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	if err := os.MkdirAll(paths.ProxySitesDir, 0755); err != nil {
		return err
	}

	upstream := fmt.Sprintf("%s:%d", paths.ServiceAlias(projectName, serviceName), port)
	var builder strings.Builder
	for index, domain := range domains {
		if index > 0 {
			builder.WriteByte('\n')
		}
		fmt.Fprintf(&builder, "%s {\n", domain)
		fmt.Fprintf(&builder, "    reverse_proxy %s {\n", upstream)
		builder.WriteString("        lb_try_duration 5s\n")
		builder.WriteString("        lb_try_interval 250ms\n")
		builder.WriteString("    }\n")
		builder.WriteString("}\n")
	}
	return os.WriteFile(filePath, []byte(builder.String()), 0644)
}

func RemoveSite(projectName string, serviceName string) error {
	err := os.Remove(paths.ServiceCaddyFile(projectName, serviceName))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func ValidateAndReload() error {
	validateCommand := exec.Command(
		"docker", "compose", "-f", paths.ProxyCompose,
		"exec", "-T", "caddy",
		"caddy", "validate", "--config", "/etc/caddy/Caddyfile",
	)
	if output, err := validateCommand.CombinedOutput(); err != nil {
		return fmt.Errorf("caddy validate failed: %s", strings.TrimSpace(string(output)))
	}

	reloadCommand := exec.Command(
		"docker", "compose", "-f", paths.ProxyCompose,
		"exec", "-T", "caddy",
		"caddy", "reload", "--config", "/etc/caddy/Caddyfile",
	)
	if output, err := reloadCommand.CombinedOutput(); err != nil {
		return fmt.Errorf("caddy reload failed: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

func FormatSiteConfig(projectName string, serviceName string, domains []string, port int) string {
	upstream := fmt.Sprintf("%s:%d", paths.ServiceAlias(projectName, serviceName), port)
	var builder strings.Builder
	for index, domain := range domains {
		if index > 0 {
			builder.WriteByte('\n')
		}
		fmt.Fprintf(&builder, "%s {\n    reverse_proxy %s {\n        lb_try_duration 5s\n        lb_try_interval 250ms\n    }\n}\n", domain, upstream)
	}
	return builder.String()
}
