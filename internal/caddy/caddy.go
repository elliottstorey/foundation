package caddy

import (
	"os"
	"os/exec"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
)

type DomainEntry struct {
	Host       string
	RedirectTo string
}

func ReadEntries(projectName string, serviceName string) ([]DomainEntry, error) {
	content, err := os.ReadFile(paths.ServiceCaddyFile(projectName, serviceName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var entries []DomainEntry
	var current *DomainEntry
	braceDepth := 0
	for _, line := range strings.Split(string(content), "\n") {
		trimmed := strings.TrimSpace(line)
		if current == nil {
			if strings.HasSuffix(trimmed, "{") && !strings.HasPrefix(trimmed, "reverse_proxy") {
				host := strings.TrimSpace(strings.TrimSuffix(trimmed, "{"))
				if host != "" {
					current = &DomainEntry{Host: host}
					braceDepth = 1
				}
			}
			continue
		}

		if strings.HasPrefix(trimmed, "redir ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				target := strings.TrimPrefix(fields[1], "https://")
				target = strings.TrimPrefix(target, "http://")
				target = strings.TrimSuffix(target, "{uri}")
				target = strings.TrimSuffix(target, "/")
				current.RedirectTo = target
			}
		}
		if strings.HasSuffix(trimmed, "{") {
			braceDepth++
		}
		if trimmed == "}" {
			braceDepth--
			if braceDepth == 0 {
				entries = append(entries, *current)
				current = nil
			}
		}
	}
	return entries, nil
}

func ReadDomains(projectName string, serviceName string) ([]string, error) {
	entries, err := ReadEntries(projectName, serviceName)
	if err != nil {
		return nil, err
	}
	var domains []string
	for _, entry := range entries {
		if entry.RedirectTo == "" {
			domains = append(domains, entry.Host)
		} else {
			domains = append(domains, entry.Host+" -> "+entry.RedirectTo)
		}
	}
	return domains, nil
}

func HasProxyDomain(entries []DomainEntry) bool {
	for _, entry := range entries {
		if entry.RedirectTo == "" {
			return true
		}
	}
	return false
}

func WriteEntries(projectName string, serviceName string, entries []DomainEntry, port int) error {
	filePath := paths.ServiceCaddyFile(projectName, serviceName)
	if len(entries) == 0 {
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
	for index, entry := range entries {
		if index > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(entry.Host + " {\n")
		if entry.RedirectTo != "" {
			builder.WriteString("    redir https://" + entry.RedirectTo + "{uri} permanent\n")
		} else {
			builder.WriteString("    reverse_proxy " + upstream + " {\n")
			builder.WriteString("        lb_try_duration 5s\n")
			builder.WriteString("        lb_try_interval 250ms\n")
			builder.WriteString("    }\n")
		}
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
