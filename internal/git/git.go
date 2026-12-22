package git

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
	"github.com/elliottstorey/foundation/internal/ui"
)

func IsGitSource(source string) bool {
	lower := strings.ToLower(strings.TrimSpace(source))
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "git@") ||
		strings.HasSuffix(lower, ".git")
}

func InferServiceName(source string) string {
	cleaned := strings.TrimSpace(source)
	cleaned = strings.TrimSuffix(cleaned, "/")

	if IsGitSource(cleaned) {
		cleaned = strings.TrimSuffix(cleaned, ".git")
		if index := strings.LastIndexAny(cleaned, "/:"); index >= 0 {
			cleaned = cleaned[index+1:]
		}
		return paths.SanitizeName(cleaned)
	}

	if index := strings.Index(cleaned, "@"); index >= 0 {
		cleaned = cleaned[:index]
	}
	if index := strings.LastIndex(cleaned, "/"); index >= 0 {
		cleaned = cleaned[index+1:]
	}
	if index := strings.Index(cleaned, ":"); index >= 0 {
		cleaned = cleaned[:index]
	}
	return paths.SanitizeName(cleaned)
}

func Clone(repoURL string, branch string, destinationDir string) error {
	if err := os.MkdirAll(filepath.Dir(destinationDir), 0755); err != nil {
		return err
	}
	_ = os.RemoveAll(destinationDir)

	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, repoURL, destinationDir)
	_, err := runCaptured(gitEnv(), "git", args...)
	if err != nil {
		details := err.Error()
		if isAuthError(details) {
			return ui.NewDetailedError(
				fmt.Sprintf("Couldn't access %s", repoURL),
				"Make sure your server's SSH key (~/.ssh) has access (test with: ssh -T git@github.com) and use the git@... URL for private repos.",
				details,
			)
		}
		return ui.NewDetailedError(fmt.Sprintf("Couldn't clone %s", repoURL), "", details)
	}
	return nil
}

func CurrentSHA(repoDir string) (string, error) {
	return runCaptured(nil, "git", "-C", repoDir, "rev-parse", "--short", "HEAD")
}

func FetchAndCheckUpdate(repoDir string, branch string) (bool, string, error) {
	fetchArgs := []string{"-C", repoDir, "fetch", "--depth", "1", "origin"}
	if branch != "" {
		fetchArgs = append(fetchArgs, branch)
	}
	if _, err := runCaptured(gitEnv(), "git", fetchArgs...); err != nil {
		return false, "", ui.NewDetailedError("Couldn't check for repository updates", "", err.Error())
	}

	localSHA, err := runCaptured(nil, "git", "-C", repoDir, "rev-parse", "HEAD")
	if err != nil {
		return false, "", err
	}
	remoteSHA, err := runCaptured(nil, "git", "-C", repoDir, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return false, "", err
	}
	if localSHA == remoteSHA {
		return false, shortSHA(localSHA), nil
	}

	if _, err := runCaptured(nil, "git", "-C", repoDir, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return false, "", err
	}
	return true, shortSHA(remoteSHA), nil
}

func BuildImage(repoDir string, projectName string, serviceName string, sha string) (string, bool, error) {
	taggedImage := fmt.Sprintf("foundation-%s-%s:%s", projectName, serviceName, sha)
	latestTag := fmt.Sprintf("foundation-%s-%s:latest", projectName, serviceName)

	dockerfilePath := filepath.Join(repoDir, "Dockerfile")
	if _, err := os.Stat(dockerfilePath); err == nil {
		args := []string{"build", "-t", taggedImage, "-t", latestTag, repoDir}
		if output, err := runCombined(nil, "docker", args...); err != nil {
			return "", false, ui.NewDetailedError(
				fmt.Sprintf("Build failed for %s", serviceName),
				"Check your Dockerfile and try again.",
				output,
			)
		}
		return latestTag, false, nil
	}

	if err := os.MkdirAll(paths.TempDir, 0700); err != nil {
		return "", true, err
	}
	buildEnv := append(os.Environ(),
		"BUILDKIT_HOST=docker-container://"+paths.BuildkitName,
		"TMPDIR="+paths.TempDir,
	)
	args := []string{"build", repoDir, "--name", taggedImage}
	if output, err := runCombined(buildEnv, "railpack", args...); err != nil {
		hint := "If your app needs custom setup, add a Dockerfile at the repo root."
		if strings.Contains(strings.ToLower(output), "permission denied") {
			hint = "The app builder hit a permission error. Re-run `foundation init` to reset permissions."
		}
		return "", true, ui.NewDetailedError(
			fmt.Sprintf("Build failed for %s", serviceName),
			hint,
			output,
		)
	}
	if _, err := runCaptured(nil, "docker", "tag", taggedImage, latestTag); err != nil {
		return "", true, err
	}
	return latestTag, true, nil
}

func gitEnv() []string {
	return append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_SSH_COMMAND=ssh -o StrictHostKeyChecking=accept-new",
	)
}

func isAuthError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "could not read username") ||
		strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "terminal prompts disabled")
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func runCaptured(env []string, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	if env != nil {
		command.Env = env
	}
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("%s", message)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func runCombined(env []string, name string, args ...string) (string, error) {
	command := exec.Command(name, args...)
	if env != nil {
		command.Env = env
	}
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}
