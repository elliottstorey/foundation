package sys

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
)

const proxyComposeContent = `services:
  caddy:
    image: caddy:2-alpine
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - ./sites:/etc/caddy/sites:ro
      - caddy_data:/data
      - caddy_config:/config
    networks:
      - foundation-net

  buildkit:
    image: moby/buildkit:latest
    container_name: foundation-buildkit
    restart: unless-stopped
    privileged: true

volumes:
  caddy_data:
  caddy_config:

networks:
  foundation-net:
    external: true
`

const caddyfileContent = `import /etc/caddy/sites/*.caddy
`

const systemdServiceTemplate = `[Unit]
Description=Foundation Auto-Deploy
After=network.target docker.service
Requires=docker.service

[Service]
Type=oneshot
ExecStart=/usr/local/bin/foundation service deploy
User=%s
StandardOutput=journal
StandardError=journal
`

const systemdTimerContent = `[Unit]
Description=Run Foundation auto-deploy every 3 minutes

[Timer]
OnBootSec=1m
OnUnitActiveSec=3m

[Install]
WantedBy=timers.target
`

type HostMetrics struct {
	Hostname    string
	CPUPercent  float64
	MemUsedGB   float64
	MemTotalGB  float64
	DiskUsedGB  float64
	DiskTotalGB float64
}

func BootstrapServer() error {
	serviceUser := strings.TrimSpace(os.Getenv("SUDO_USER"))
	if serviceUser == "" {
		serviceUser = "root"
	}
	if err := ensureDocker(); err != nil {
		return err
	}
	if err := ensureRailpack(); err != nil {
		return err
	}
	if err := ensureUFW(); err != nil {
		return err
	}
	if err := ensureFilesystem(); err != nil {
		return err
	}
	if err := ensureNetwork(); err != nil {
		return err
	}
	if err := ensureProxyStack(); err != nil {
		return err
	}
	if err := ensureSystemdTimer(serviceUser); err != nil {
		return err
	}
	return ensureOwnerPermissions(serviceUser)
}

func ensureOwnerPermissions(user string) error {
	if user == "" || user == "root" {
		return nil
	}
	if err := runQuiet(fmt.Sprintf("usermod -aG docker %s", user)); err != nil {
		return fmt.Errorf("failed to grant %s access to Docker: %w", user, err)
	}
	if err := runQuiet(fmt.Sprintf("chown -R %s:%s %s", user, user, paths.RootDir)); err != nil {
		return fmt.Errorf("failed to set directory ownership for %s: %w", user, err)
	}
	return nil
}

func ensureDocker() error {
	if _, err := exec.LookPath("docker"); err != nil {
		ui.Step("Installing Docker...")
		if err := runQuiet("curl -fsSL https://get.docker.com | sh"); err != nil {
			return fmt.Errorf("failed to install Docker: %w", err)
		}
		if err := runQuiet("systemctl enable --now docker"); err != nil {
			return fmt.Errorf("failed to start Docker: %w", err)
		}
		ui.Success("Docker installed")
		return nil
	}
	if err := runQuiet("systemctl enable --now docker"); err != nil {
		return fmt.Errorf("failed to start Docker: %w", err)
	}
	ui.Success("Docker ready")
	return nil
}

func ensureRailpack() error {
	if _, err := exec.LookPath("railpack"); err == nil {
		ui.Success("Builder ready")
		return nil
	}
	ui.Step("Installing app builder...")
	if err := runQuiet("curl -sSL https://railpack.com/install.sh | sh"); err != nil {
		return fmt.Errorf("failed to install app builder: %w", err)
	}
	ui.Success("Builder installed")
	return nil
}

func ensureUFW() error {
	if _, err := exec.LookPath("ufw"); err != nil {
		if _, aptErr := exec.LookPath("apt-get"); aptErr != nil {
			ui.Warn("Firewall tool (ufw) not found — make sure only ports 22, 80, and 443 are open")
			return nil
		}
		ui.Step("Installing firewall...")
		if err := runQuiet("DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ufw"); err != nil {
			return fmt.Errorf("failed to install firewall: %w", err)
		}
	}
	script := "ufw allow 22/tcp && ufw allow 80/tcp && ufw allow 443/tcp && ufw --force enable"
	if err := runQuiet(script); err != nil {
		return fmt.Errorf("failed to configure firewall: %w", err)
	}
	ui.Success("Firewall configured (ports 22, 80, 443)")
	return nil
}

func ensureFilesystem() error {
	for _, dir := range []string{paths.ProxySitesDir, paths.ProjectsDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(paths.ProxyCaddyfile, []byte(caddyfileContent), 0644); err != nil {
		return err
	}
	return os.WriteFile(paths.ProxyCompose, []byte(proxyComposeContent), 0644)
}

func ensureNetwork() error {
	check := exec.Command("docker", "network", "inspect", paths.NetworkName)
	if err := check.Run(); err == nil {
		return nil
	}
	return runQuiet("docker network create " + paths.NetworkName)
}

func ensureProxyStack() error {
	if !isFoundationProxyRunning() {
		for _, port := range []int{80, 443} {
			if err := checkPortFree(port); err != nil {
				return err
			}
		}
	}

	ui.Step("Starting reverse proxy...")
	if err := runQuiet(fmt.Sprintf("docker compose -f %s up -d --quiet-pull", paths.ProxyCompose)); err != nil {
		return fmt.Errorf("failed to start reverse proxy: %w", err)
	}
	ui.Success("Reverse proxy running")
	return nil
}

func isFoundationProxyRunning() bool {
	output, err := exec.Command("docker", "compose", "-f", paths.ProxyCompose, "ps", "-q", "caddy").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(output)) != ""
}

func checkPortFree(port int) error {
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err == nil {
		_ = listener.Close()
		return nil
	}

	owner := identifyPortOwner(port)
	if owner != "" {
		return fmt.Errorf("port %d is already in use by %s. Stop it first, then re-run: foundation init", port, owner)
	}
	return fmt.Errorf("port %d is already in use. Free ports 80 and 443, then re-run: foundation init", port)
}

func identifyPortOwner(port int) string {
	filter := fmt.Sprintf(":%d->", port)
	output, err := exec.Command("docker", "ps", "--format", "{{.Names}} {{.Ports}}").Output()
	if err == nil {
		for _, line := range strings.Split(string(output), "\n") {
			if strings.Contains(line, filter) {
				fields := strings.Fields(line)
				if len(fields) > 0 {
					return fmt.Sprintf("container %q", fields[0])
				}
			}
		}
	}

	ssOutput, err := exec.Command("ss", "-tlnp", fmt.Sprintf("sport = :%d", port)).Output()
	if err == nil {
		for _, line := range strings.Split(string(ssOutput), "\n") {
			if strings.Contains(line, "users:") {
				start := strings.Index(line, `(("`)
				if start >= 0 {
					rest := line[start+3:]
					if end := strings.Index(rest, `"`); end > 0 {
						return fmt.Sprintf("process %q", rest[:end])
					}
				}
			}
		}
	}
	return ""
}

func ensureSystemdTimer(serviceUser string) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	serviceContent := fmt.Sprintf(systemdServiceTemplate, serviceUser)
	if err := os.WriteFile("/etc/systemd/system/foundation-deploy.service", []byte(serviceContent), 0644); err != nil {
		return err
	}
	if err := os.WriteFile("/etc/systemd/system/foundation-deploy.timer", []byte(systemdTimerContent), 0644); err != nil {
		return err
	}
	if err := runQuiet("systemctl daemon-reload && systemctl enable --now foundation-deploy.timer"); err != nil {
		return fmt.Errorf("failed to enable auto-deploy timer: %w", err)
	}
	ui.Success("Auto-deploy enabled (every 3m)")
	return nil
}

func AcquireDeployLock() (*os.File, bool, error) {
	file, err := os.OpenFile(paths.LockFile, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, false, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		_ = file.Close()
		if err == syscall.EWOULDBLOCK {
			return nil, false, nil
		}
		return nil, false, err
	}
	return file, true, nil
}

func ReleaseDeployLock(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
}

func RemoteArch(arch string) (string, error) {
	switch strings.TrimSpace(arch) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("unsupported architecture: %s", arch)
	}
}

func runQuiet(script string) error {
	command := exec.Command("sh", "-c", script)
	output, err := command.CombinedOutput()
	if err != nil {
		details := strings.TrimSpace(string(output))
		if details != "" {
			return fmt.Errorf("%s", details)
		}
		return err
	}
	return nil
}
