package cmd

import (
	"fmt"
	"os"
	"runtime"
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
		Short: "Bootstrap a Linux VPS for Foundation",
		RunE: func(cmd *cobra.Command, args []string) error {
			if localMode {
				return runLocalInit(skipConfirm)
			}

			host := strings.TrimSpace(serverFlag)
			if host == "" {
				host = strings.TrimSpace(os.Getenv("FOUNDATION_SERVER"))
			}
			if host == "" {
				selectedHost, err := pickServerHost()
				if err != nil {
					return err
				}
				host = selectedHost
			}
			return runRemoteInit(host)
		},
	}

	command.Flags().BoolVar(&localMode, "local", false, "Initialize this local Linux machine")
	command.Flags().BoolVarP(&skipConfirm, "yes", "y", false, "Skip confirmation prompts")
	return command
}

func runLocalInit(skipConfirm bool) error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("foundation init --local is only supported on Linux")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("foundation init --local must be run as root")
	}

	hostname, _ := os.Hostname()
	confirmed, err := confirmOrYes(fmt.Sprintf("Initialize Foundation on %q?", hostname), skipConfirm)
	if err != nil {
		return err
	}
	if !confirmed {
		ui.Info("Cancelled.")
		return nil
	}

	ui.Heading("Initializing Foundation")
	if err := sys.BootstrapServer(); err != nil {
		return err
	}
	ui.Success("Foundation is ready.")
	return nil
}

func runRemoteInit(host string) error {
	ui.Info(fmt.Sprintf("Detecting architecture on %s...", host))
	rawArch, err := ssh.RunOutput(host, "uname -m")
	if err != nil {
		return fmt.Errorf("failed to connect to %s: %w", host, err)
	}
	arch, err := sys.RemoteArch(rawArch)
	if err != nil {
		return err
	}

	downloadURL := releaseDownloadURL(arch)
	ui.Info(fmt.Sprintf("Installing foundation (linux/%s) on %s...", arch, host))

	installScript := fmt.Sprintf(
		"curl -fsSL %s -o /tmp/foundation && chmod +x /tmp/foundation && mv /tmp/foundation /usr/local/bin/foundation && /usr/local/bin/foundation init --local -y",
		ssh.ShellQuote(downloadURL),
	)
	if err := ssh.RunInteractive(host, installScript); err != nil {
		return err
	}

	fmt.Println()
	ui.Success("Server initialized!")
	ui.Info("Add this to your shell to target it automatically:")
	ui.Muted(fmt.Sprintf("  export FOUNDATION_SERVER=%s", host))
	return nil
}

func releaseDownloadURL(arch string) string {
	assetName := fmt.Sprintf("foundation-linux-%s", arch)
	if version != "" && version != "dev" {
		return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", githubRepo, version, assetName)
	}
	return fmt.Sprintf("https://github.com/%s/releases/latest/download/%s", githubRepo, assetName)
}
