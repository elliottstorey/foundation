package sys

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/elliottstorey/foundation/internal/paths"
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

const systemdServiceContent = `[Unit]
Description=Foundation Auto-Deploy
After=network.target docker.service
Requires=docker.service

[Service]
Type=oneshot
ExecStart=/usr/local/bin/foundation service deploy
User=root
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
	Hostname  string
	CPUPercent float64
	MemUsedGB  float64
	MemTotalGB float64
	DiskUsedGB float64
	DiskTotalGB float64
}

func BootstrapServer() error {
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
	return ensureSystemdTimer()
}

func ensureDocker() error {
	if _, err := exec.LookPath("docker"); err != nil {
		if err := runShell("curl -fsSL https://get.docker.com | sh"); err != nil {
			return fmt.Errorf("failed to install docker: %w", err)
		}
	}
	return runShell("systemctl enable --now docker")
}

func ensureRailpack() error {
	if _, err := exec.LookPath("railpack"); err == nil {
		return nil
	}
	if err := runShell("curl -sSL https://railpack.com/install.sh | sh"); err != nil {
		return fmt.Errorf("failed to install railpack: %w", err)
	}
	return nil
}

func ensureUFW() error {
	if _, err := exec.LookPath("ufw"); err != nil {
		if _, aptErr := exec.LookPath("apt-get"); aptErr != nil {
			fmt.Println("! ufw not found; please make sure only ports 22, 80, and 443 are open")
			return nil
		}
		if err := runShell("apt-get update -qq && apt-get install -y -qq ufw"); err != nil {
			return fmt.Errorf("failed to install ufw: %w", err)
		}
	}
	commands := []string{
		"ufw allow 22/tcp",
		"ufw allow 80/tcp",
		"ufw allow 443/tcp",
		"ufw --force enable",
	}
	for _, cmd := range commands {
		if err := runShell(cmd); err != nil {
			return fmt.Errorf("failed to configure firewall: %w", err)
		}
	}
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
	return runStreaming("docker", "network", "create", paths.NetworkName)
}

func ensureProxyStack() error {
	return runStreaming("docker", "compose", "-f", paths.ProxyCompose, "up", "-d")
}

func ensureSystemdTimer() error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	if err := os.WriteFile("/etc/systemd/system/foundation-deploy.service", []byte(systemdServiceContent), 0644); err != nil {
		return err
	}
	if err := os.WriteFile("/etc/systemd/system/foundation-deploy.timer", []byte(systemdTimerContent), 0644); err != nil {
		return err
	}
	return runShell("systemctl daemon-reload && systemctl enable --now foundation-deploy.timer")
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

func runShell(script string) error {
	command := exec.Command("sh", "-c", script)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func runStreaming(name string, args ...string) error {
	command := exec.Command(name, args...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}
