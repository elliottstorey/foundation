package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/elliottstorey/foundation/internal/docker"
	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ssh"
	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

var ErrAlreadyReported = errors.New("already reported")

const (
	manualServerOption = "Enter another server..."
	cliShort           = "Deploy apps to your own server from one simple CLI."
)

var (
	version         = "dev"
	serverFlag      string
	projectFlag     string
	inferredProject string
)

var rootCmd = &cobra.Command{
	Use:   "foundation",
	Short: cliShort,
	Long: ui.BrandStyle.Render("Foundation") + "\n" +
		cliShort + "\n\n" +
		"Point it at your Linux server once, then deploy Git repos and containers,\n" +
		"manage domains and environment variables, and check logs from anywhere.\n" +
		"With automatic HTTPS, zero-downtime updates, and no config files in your projects.",
	Version:       version,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func init() {
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.PersistentFlags().StringVarP(&serverFlag, "server", "s", "", "SSH host alias from ~/.ssh/config (or user@host)")
	rootCmd.PersistentFlags().StringVarP(&projectFlag, "project", "p", "", "Target project (inferred from current directory if it exists)")
	rootCmd.PersistentFlags().StringVar(&inferredProject, "inferred-project", "", "Client working directory project hint")
	_ = rootCmd.PersistentFlags().MarkHidden("inferred-project")

	rootCmd.SetUsageTemplate(styledUsageTemplate())

	rootCmd.AddCommand(
		newInitCmd(),
		newStatusCmd(),
		newServiceListCmd(),
		newServiceAddCmd(),
		newServiceDeployCmd(),
		newServiceRestartCmd(),
		newServiceLogsCmd(),
		newServiceExecCmd(),
		newServiceRemoveCmd(),
		newServiceRenameCmd(),
		newProjectCmd(),
		newEnvCmd(),
		newDomainCmd(),
		newVolumeCmd(),
		newCompletionCmd(),
	)
}

func styledUsageTemplate() string {
	return ui.SectionStyle.Render("Usage:") + `{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

` + ui.SectionStyle.Render("Aliases:") + `
  {{.NameAndAliases}}{{end}}{{if .HasAvailableSubCommands}}

` + ui.SectionStyle.Render("Commands:") + `{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

` + ui.SectionStyle.Render("Flags:") + `
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

` + ui.SectionStyle.Render("Global Flags:") + `
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableSubCommands}}

Use "{{.CommandPath}} [command] --help" for more information about a command.{{end}}
`
}

func Execute() error {
	rawArgs := os.Args[1:]
	if shouldRouteRemote(rawArgs) {
		serverHost, forwardArgs, err := extractServerAndForwardArgs(rawArgs)
		if err != nil {
			return err
		}
		if serverHost == "" {
			serverHost = strings.TrimSpace(os.Getenv("FOUNDATION_SERVER"))
		}

		if serverHost != "" || !paths.ServerModeExists() {
			if serverHost == "" {
				serverHost, err = pickServerHost(true)
				if err != nil {
					return err
				}
			}
			forwardArgs = attachInferredProject(forwardArgs)
			if err := ssh.ForwardCommand(serverHost, forwardArgs); err != nil {
				return ErrAlreadyReported
			}
			return nil
		}
	}

	return rootCmd.Execute()
}

func shouldRouteRemote(args []string) bool {
	if len(args) == 0 {
		return false
	}

	var positional []string
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "--" {
			break
		}
		switch arg {
		case "-h", "--help", "-v", "--version":
			return false
		case "-s", "--server", "-p", "--project", "--inferred-project":
			skipNext = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		positional = append(positional, arg)
	}

	if len(positional) == 0 {
		return false
	}
	for _, word := range positional {
		if word == "help" {
			return false
		}
	}

	switch positional[0] {
	case "init", "completion":
		return false
	case "project", "env", "domain", "volume":
		return len(positional) > 1
	default:
		return true
	}
}

func findFirstCommand(args []string) string {
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if arg == "-s" || arg == "--server" || arg == "-p" || arg == "--project" || arg == "--inferred-project" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		return arg
	}
	return ""
}

func extractServerAndForwardArgs(args []string) (string, []string, error) {
	var serverHost string
	var forwardArgs []string
	afterDoubleDash := false

	for index := 0; index < len(args); index++ {
		arg := args[index]
		if afterDoubleDash {
			forwardArgs = append(forwardArgs, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			forwardArgs = append(forwardArgs, arg)
			continue
		}
		if arg == "-s" || arg == "--server" {
			if index+1 >= len(args) {
				return "", nil, fmt.Errorf("flag %s requires a server (e.g. you@203.0.113.10)", arg)
			}
			serverHost = args[index+1]
			index++
			continue
		}
		if strings.HasPrefix(arg, "--server=") {
			serverHost = strings.TrimPrefix(arg, "--server=")
			continue
		}
		if strings.HasPrefix(arg, "-s=") {
			serverHost = strings.TrimPrefix(arg, "-s=")
			continue
		}
		forwardArgs = append(forwardArgs, arg)
	}
	return serverHost, forwardArgs, nil
}

func attachInferredProject(args []string) []string {
	firstCommand := findFirstCommand(args)
	switch firstCommand {
	case "ls", "add", "deploy", "restart", "logs", "exec", "rm", "rename", "env", "domain", "volume":
	default:
		return args
	}
	if hasProjectFlag(args) {
		return args
	}
	workingDir, err := os.Getwd()
	if err != nil {
		return args
	}
	candidate := paths.SanitizeName(filepath.Base(workingDir))
	if candidate == "" {
		return args
	}
	result := make([]string, 0, len(args)+2)
	result = append(result, "--inferred-project", candidate)
	result = append(result, args...)
	return result
}

func hasProjectFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "-p" || arg == "--project" || strings.HasPrefix(arg, "--project=") || strings.HasPrefix(arg, "-p=") {
			return true
		}
	}
	return false
}

func pickServerHost(showTip bool) (string, error) {
	if !ui.IsInteractive() {
		return "", fmt.Errorf("no server specified. Pass -s <host> or set FOUNDATION_SERVER")
	}

	hosts, err := ssh.ReadConfigHosts()
	if err != nil {
		return "", err
	}

	if len(hosts) > 0 {
		options := append(hosts, manualServerOption)
		chosen, err := ui.PromptSelect("Which server?", options)
		if err != nil {
			return "", err
		}
		if chosen != manualServerOption {
			if showTip {
				ui.TipStderr("export this to skip picking a server:", fmt.Sprintf("export FOUNDATION_SERVER=%s", chosen))
			}
			return chosen, nil
		}
	}

	host, err := ui.PromptInput("Enter server (SSH alias or user@host)", "prod", "")
	if err != nil {
		return "", err
	}
	if host == "" {
		return "", fmt.Errorf("no server specified. Pass -s <host> or set FOUNDATION_SERVER")
	}
	if strings.ContainsAny(host, " \t\n") || strings.HasPrefix(host, "-") {
		return "", fmt.Errorf("invalid server %q: expected an SSH host alias or user@host", host)
	}
	if showTip {
		ui.TipStderr("add a Host alias in ~/.ssh/config, then export it:", "export FOUNDATION_SERVER=<alias>")
	}
	return host, nil
}

func resolveProject() (string, error) {
	if projectFlag != "" {
		if !paths.ProjectExists(projectFlag) {
			return "", fmt.Errorf("project %q does not exist (create it with: foundation project create %s)", projectFlag, projectFlag)
		}
		ui.Muted(fmt.Sprintf("Using project %q", projectFlag))
		return projectFlag, nil
	}

	candidate := inferredProject
	if candidate == "" {
		workingDir, err := os.Getwd()
		if err == nil {
			candidate = paths.SanitizeName(filepath.Base(workingDir))
		}
	}
	if candidate != "" && paths.ProjectExists(candidate) {
		ui.Muted(fmt.Sprintf("Using project %q", candidate))
		return candidate, nil
	}

	if ui.IsInteractive() {
		projects, err := paths.ListProjects()
		if err != nil {
			return "", err
		}
		if len(projects) == 0 {
			return "", fmt.Errorf("no projects yet (create one with: foundation project create <name>)")
		}
		selected, err := ui.PromptSelect("Which project?", projects)
		if err != nil {
			return "", err
		}
		ui.Muted(fmt.Sprintf("Using project %q", selected))
		return selected, nil
	}

	if candidate != "" {
		return "", fmt.Errorf("project %q does not exist. Pass -p <project> or run: foundation project create %s", candidate, candidate)
	}
	return "", fmt.Errorf("no project specified. Pass -p <project>")
}

func resolveService(projectName string, compose *docker.ComposeFile, args []string) (string, error) {
	if len(args) > 0 {
		serviceName := args[0]
		if _, exists := compose.Services[serviceName]; !exists {
			return "", fmt.Errorf("service %q not found in project %q", serviceName, projectName)
		}
		return serviceName, nil
	}

	names := compose.ServiceNames()
	if len(names) == 0 {
		return "", fmt.Errorf("project %q has no services yet", projectName)
	}
	if !ui.IsInteractive() {
		return "", fmt.Errorf("service name is required")
	}
	return ui.PromptSelect(fmt.Sprintf("Which service in %s?", projectName), names)
}

func confirmOrYes(prompt string, skipConfirm bool) (bool, error) {
	if skipConfirm {
		return true, nil
	}
	if !ui.IsInteractive() {
		return false, fmt.Errorf("confirmation required in non-interactive mode (pass -y)")
	}
	return ui.PromptConfirm(prompt, false)
}
