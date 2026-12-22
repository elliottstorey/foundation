package cmd

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/elliottstorey/foundation/internal/ssh"
	"github.com/elliottstorey/foundation/internal/sys"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

const githubRepo = "elliottstorey/foundation"

func newInitCmd() *cobra.Command {
	var localMode bool
	var skipConfirm bool

	command := &cobra.Command{
		Use:   "init",
		Short: "Set up a Linux server for deployments",
		RunE: func(cmd *cobra.Command, args []string) error {
			if localMode {
				return runLocalInit(skipConfirm)
			}

			host := strings.TrimSpace(serverFlag)
			if host == "" {
				host = strings.TrimSpace(os.Getenv("FOUNDATION_SERVER"))
			}
			if host == "" {
				selectedHost, err := pickServerHost(false)
				if err != nil {
					return err
				}
				host = selectedHost
			}
			return runRemoteInit(host)
		},
	}

	command.Flags().BoolVar(&localMode, "local", false, "Set up this local Linux server")
	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip confirmation prompts")
	return command
}

func runLocalInit(skipConfirm bool) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("foundation init --local is only supported on Linux")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("foundation init --local must be run as root (try: sudo foundation init --local)")
	}

	hostname, _ := os.Hostname()
	confirmed, err := confirmOrYes(fmt.Sprintf("Set up Foundation on %q?", hostname), skipConfirm)
	if err != nil {
		return err
	}
	if !confirmed {
		ui.Info("Cancelled.")
		return nil
	}

	ui.Heading(fmt.Sprintf("Setting up Foundation on %s", hostname))
	fmt.Println()
	if err := sys.BootstrapServer(); err != nil {
		return err
	}
	fmt.Println()
	ui.Success("Foundation is ready.")
	return nil
}

func runRemoteInit(host string) error {
	ui.Step(fmt.Sprintf("Setting up %s...", host))
	baseURL := releaseBaseURL()

	installScript := fmt.Sprintf(
		`arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
esac
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
curl -fsSL %s/foundation-linux-"$arch" -o "$tmp" || { echo "Failed to download Foundation binary." >&2; exit 1; }
chmod +x "$tmp"
if [ "$(id -u)" -eq 0 ]; then
  mv "$tmp" /usr/local/bin/foundation && /usr/local/bin/foundation init --local -y
else
  sudo mv "$tmp" /usr/local/bin/foundation && sudo /usr/local/bin/foundation init --local -y
fi`,
		ssh.ShellQuote(baseURL),
	)
	if err := ssh.RunInteractive(host, installScript); err != nil {
		return ErrAlreadyReported
	}
	ssh.ResetConnection(host)

	fmt.Println()
	ui.Success(fmt.Sprintf("%s is ready!", host))
	printServerAliasTip(host)
	return nil
}

func printServerAliasTip(host string) {
	if !ssh.HasKeyAuth(host) {
		fmt.Println()
		ui.Tip("for passwordless deploys, run:", fmt.Sprintf("ssh-copy-id %s", host))
	}
	if strings.TrimSpace(os.Getenv("FOUNDATION_SERVER")) == host {
		return
	}
	hosts, _ := ssh.ReadConfigHosts()
	if slices.Contains(hosts, host) {
		fmt.Println()
		ui.Tip("set this to skip picking a server:", fmt.Sprintf("export FOUNDATION_SERVER=%s", host))
		return
	}

	userPart, hostName, hasUser := strings.Cut(host, "@")
	if !hasUser {
		hostName = host
	}
	snippet := fmt.Sprintf("Host prod\n  HostName %s", hostName)
	if hasUser && userPart != "" {
		snippet += fmt.Sprintf("\n  User %s", userPart)
	}
	snippet += "\n\nexport FOUNDATION_SERVER=prod"
	fmt.Println()
	ui.Tip("add this to ~/.ssh/config, then export FOUNDATION_SERVER:", snippet)
}

func releaseBaseURL() string {
	if version != "" && version != "dev" {
		return fmt.Sprintf("https://github.com/%s/releases/download/%s", githubRepo, version)
	}
	return fmt.Sprintf("https://github.com/%s/releases/latest/download", githubRepo)
}
