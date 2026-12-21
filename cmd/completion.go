package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/elliottstorey/foundation/internal/ui"
	"github.com/spf13/cobra"
)

func newCompletionCmd() *cobra.Command {
	command := &cobra.Command{
		Use:   "completion",
		Short: "Set up tab completion for your shell",
	}
	command.AddCommand(
		newCompletionInstallCmd(),
		newCompletionScriptCmd("zsh", "Print zsh completion script", func() error { return rootCmd.GenZshCompletion(os.Stdout) }),
		newCompletionScriptCmd("bash", "Print bash completion script", func() error { return rootCmd.GenBashCompletionV2(os.Stdout, true) }),
		newCompletionScriptCmd("fish", "Print fish completion script", func() error { return rootCmd.GenFishCompletion(os.Stdout, true) }),
	)
	return command
}

func newCompletionScriptCmd(name string, short string, generate func() error) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			return generate()
		},
	}
}

func newCompletionInstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "install",
		Short: "Install tab completion for your current shell",
		RunE: func(cmd *cobra.Command, args []string) error {
			shellName := filepath.Base(os.Getenv("SHELL"))
			homeDir, err := os.UserHomeDir()
			if err != nil {
				return err
			}

			switch shellName {
			case "zsh":
				return installZshCompletion(homeDir)
			case "bash":
				return installBashCompletion(homeDir)
			case "fish":
				return installFishCompletion(homeDir)
			default:
				return fmt.Errorf("unsupported shell %q (use: foundation completion zsh|bash|fish)", shellName)
			}
		},
	}
}

func installZshCompletion(homeDir string) error {
	for _, siteDir := range []string{"/opt/homebrew/share/zsh/site-functions", "/usr/local/share/zsh/site-functions"} {
		if isDirWritable(siteDir) {
			target := filepath.Join(siteDir, "_foundation")
			if err := writeCompletionFile(target, func(file *os.File) error { return rootCmd.GenZshCompletion(file) }); err != nil {
				return err
			}
			ui.Success(fmt.Sprintf("Installed zsh completions at %s", target))
			ui.Muted("Restart your terminal to enable tab completion.")
			return nil
		}
	}

	rcPath := filepath.Join(homeDir, ".zshrc")
	sourceLine := "source <(foundation completion zsh)"
	return offerAppendToRC(rcPath, sourceLine, "zsh")
}

func installBashCompletion(homeDir string) error {
	target := filepath.Join(homeDir, ".local", "share", "bash-completion", "completions", "foundation")
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	if err := writeCompletionFile(target, func(file *os.File) error { return rootCmd.GenBashCompletionV2(file, true) }); err != nil {
		return err
	}
	ui.Success(fmt.Sprintf("Installed bash completions at %s", target))
	ui.Muted("Restart your terminal to enable tab completion.")
	return nil
}

func installFishCompletion(homeDir string) error {
	target := filepath.Join(homeDir, ".config", "fish", "completions", "foundation.fish")
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	if err := writeCompletionFile(target, func(file *os.File) error { return rootCmd.GenFishCompletion(file, true) }); err != nil {
		return err
	}
	ui.Success(fmt.Sprintf("Installed fish completions at %s", target))
	ui.Muted("Restart your terminal to enable tab completion.")
	return nil
}

func offerAppendToRC(rcPath string, line string, shellName string) error {
	existing, _ := os.ReadFile(rcPath)
	if strings.Contains(string(existing), line) {
		ui.Success(fmt.Sprintf("Tab completion is already enabled in %s", rcPath))
		return nil
	}

	if !ui.IsInteractive() {
		return fmt.Errorf("add this line to %s:\n  %s", rcPath, line)
	}

	confirmed, err := ui.PromptConfirm(fmt.Sprintf("Add tab completion line to %s?", rcPath), true)
	if err != nil {
		return err
	}
	if !confirmed {
		ui.Muted(fmt.Sprintf("To enable %s completion later, add this line to %s:", shellName, rcPath))
		fmt.Printf("  %s\n", line)
		return nil
	}

	file, err := os.OpenFile(rcPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer file.Close()

	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		_, _ = file.WriteString("\n")
	}
	if _, err := file.WriteString(line + "\n"); err != nil {
		return err
	}
	ui.Success(fmt.Sprintf("Added tab completion to %s", rcPath))
	ui.Muted(fmt.Sprintf("Run `source %s` or open a new terminal to start using it.", rcPath))
	return nil
}

func writeCompletionFile(target string, generate func(*os.File) error) error {
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer file.Close()
	return generate(file)
}

func isDirWritable(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	probe, err := os.CreateTemp(dir, ".foundation-write-check-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return true
}
