package ssh

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/elliottstorey/foundation/internal/ui"
)

func ReadConfigHosts() ([]string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return ParseConfigHosts(filepath.Join(homeDir, ".ssh", "config"))
}

func ParseConfigHosts(configPath string) ([]string, error) {
	file, err := os.Open(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()

	seen := make(map[string]bool)
	var hosts []string

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "Host") {
			continue
		}
		for _, alias := range fields[1:] {
			if strings.ContainsAny(alias, "*?!") {
				continue
			}
			if !seen[alias] {
				seen[alias] = true
				hosts = append(hosts, alias)
			}
		}
	}
	return hosts, scanner.Err()
}

func ForwardCommand(host string, args []string) error {
	remoteParts := make([]string, 0, len(args)+1)
	remoteParts = append(remoteParts, "/usr/local/bin/foundation")
	for _, arg := range args {
		remoteParts = append(remoteParts, ShellQuote(arg))
	}
	quotedCommand := strings.Join(remoteParts, " ")
	notInstalledMessage := fmt.Sprintf("Foundation isn't set up on %s yet. Run: foundation init -s %s", host, host)
	remoteCommand := fmt.Sprintf(
		"if [ ! -x /usr/local/bin/foundation ]; then echo %s >&2; exit 127; fi; exec %s",
		ShellQuote(notInstalledMessage), quotedCommand,
	)

	sshArgs := buildSSHArgs(host, remoteCommand, ui.IsInteractive())
	command := exec.Command("ssh", sshArgs...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func RunInteractive(host string, remoteCommand string) error {
	sshArgs := buildSSHArgs(host, remoteCommand, ui.IsInteractive())
	command := exec.Command("ssh", sshArgs...)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func RunOutput(host string, remoteCommand string) (string, error) {
	sshArgs := buildSSHArgs(host, remoteCommand, false)
	command := exec.Command("ssh", sshArgs...)
	var stdout bytes.Buffer
	command.Stdin = os.Stdin
	command.Stdout = &stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func buildSSHArgs(host string, remoteCommand string, allocateTTY bool) []string {
	args := []string{
		"-o", "ConnectTimeout=10",
		"-o", "LogLevel=ERROR",
	}
	if socketPath := controlSocketPath(); socketPath != "" {
		args = append(args,
			"-o", "ControlMaster=auto",
			"-o", "ControlPersist=10m",
			"-o", "ControlPath="+socketPath,
		)
	}
	if allocateTTY {
		args = append(args, "-t")
	}
	args = append(args, host, remoteCommand)
	return args
}

func controlSocketPath() string {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("foundation-ssh-%d", os.Getuid()))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	return filepath.Join(dir, "%C")
}

func ResetConnection(host string) {
	socketPath := controlSocketPath()
	if socketPath == "" {
		return
	}
	command := exec.Command("ssh", "-o", "ControlPath="+socketPath, "-O", "exit", host)
	_ = command.Run()
}

func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
