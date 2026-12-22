package caddy

import (
	"os"
	"os/exec"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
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

	upstream := paths.ServiceAlias(projectName, serviceName) + ":" + itoa(port)
	var builder strings.Builder
	for index, domain := range domains {
		if index > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(domain + " {\n")
		builder.WriteString("    reverse_proxy " + upstream + " {\n")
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
		return ui.NewDetailedError(
			"Couldn't update HTTPS routing",
			"Check that the domain is valid and the reverse proxy is running.",
			string(output),
		)
	}

	reloadCommand := exec.Command(
		"docker", "compose", "-f", paths.ProxyCompose,
		"exec", "-T", "caddy",
		"caddy", "reload", "--config", "/etc/caddy/Caddyfile",
	)
	if output, err := reloadCommand.CombinedOutput(); err != nil {
		return ui.NewDetailedError(
			"Couldn't reload HTTPS routing",
			"Check that the reverse proxy is running.",
			string(output),
		)
	}
	return nil
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	position := len(digits)
	for value > 0 {
		position--
		digits[position] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[position:])
}
