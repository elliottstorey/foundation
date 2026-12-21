package git

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/elliottstorey/foundation/internal/paths"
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

func GitHubRepoInfo(source string) (sshURL string, keysURL string, ok bool) {
	cleaned := strings.TrimSuffix(strings.TrimSpace(source), "/")
	cleaned = strings.TrimSuffix(cleaned, ".git")

	var repoPath string
	switch {
	case strings.HasPrefix(cleaned, "git@github.com:"):
		repoPath = strings.TrimPrefix(cleaned, "git@github.com:")
	case strings.HasPrefix(cleaned, "https://github.com/"):
		repoPath = strings.TrimPrefix(cleaned, "https://github.com/")
	case strings.HasPrefix(cleaned, "http://github.com/"):
		repoPath = strings.TrimPrefix(cleaned, "http://github.com/")
	default:
		return "", "", false
	}

	parts := strings.Split(repoPath, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return fmt.Sprintf("git@github.com:%s/%s.git", parts[0], parts[1]),
		fmt.Sprintf("https://github.com/%s/%s/settings/keys/new", parts[0], parts[1]),
		true
}

func GenerateDeployKey(keyPath string, comment string) (string, error) {
	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(keyPath), 0700); err != nil {
			return "", err
		}
		command := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-C", comment, "-f", keyPath)
		if output, err := command.CombinedOutput(); err != nil {
			return "", fmt.Errorf("failed to generate deploy key: %s", strings.TrimSpace(string(output)))
		}
	}
	publicKey, err := os.ReadFile(keyPath + ".pub")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(publicKey)), nil
}

func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "permission denied") ||
		strings.Contains(message, "could not read username") ||
		strings.Contains(message, "authentication failed") ||
		strings.Contains(message, "repository not found") ||
		strings.Contains(message, "terminal prompts disabled")
}

func Clone(repoURL string, branch string, destinationDir string, keyPath string) error {
	if err := os.MkdirAll(filepath.Dir(destinationDir), 0755); err != nil {
		return err
	}
	_ = os.RemoveAll(destinationDir)

	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, repoURL, destinationDir)
	_, err := runOutputWithEnv(gitEnv(keyPath), "git", args...)
	return err
}

func CurrentSHA(repoDir string) (string, error) {
	return runOutput("git", "-C", repoDir, "rev-parse", "--short", "HEAD")
}

func FetchAndCheckUpdate(repoDir string, branch string, keyPath string) (bool, string, error) {
	fetchArgs := []string{"-C", repoDir, "fetch", "--depth", "1", "origin"}
	if branch != "" {
		fetchArgs = append(fetchArgs, branch)
	}
	if _, err := runOutputWithEnv(gitEnv(keyPath), "git", fetchArgs...); err != nil {
		return false, "", err
	}

	localSHA, err := runOutput("git", "-C", repoDir, "rev-parse", "HEAD")
	if err != nil {
		return false, "", err
	}
	remoteSHA, err := runOutput("git", "-C", repoDir, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return false, "", err
	}
	if localSHA == remoteSHA {
		return false, shortSHA(localSHA), nil
	}

	if _, err := runOutput("git", "-C", repoDir, "reset", "--hard", "FETCH_HEAD"); err != nil {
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
		if err := runStreaming("docker", args, nil); err != nil {
			return "", false, err
		}
		return latestTag, false, nil
	}

	buildEnv := append(os.Environ(), "BUILDKIT_HOST=docker-container://"+paths.BuildkitName)
	args := []string{"build", repoDir, "--name", taggedImage}
	if err := runStreaming("railpack", args, buildEnv); err != nil {
		return "", true, err
	}
	if _, err := runOutput("docker", "tag", taggedImage, latestTag); err != nil {
		return "", true, err
	}
	return latestTag, true, nil
}

func gitEnv(keyPath string) []string {
	sshCommand := "ssh -o StrictHostKeyChecking=accept-new"
	if keyPath != "" {
		if _, err := os.Stat(keyPath); err == nil {
			escapedKey := "'" + strings.ReplaceAll(keyPath, "'", "'\"'\"'") + "'"
			sshCommand = fmt.Sprintf("ssh -i %s -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new", escapedKey)
		}
	}
	return append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_SSH_COMMAND="+sshCommand,
	)
}

func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func runStreaming(name string, args []string, env []string) error {
	command := exec.Command(name, args...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if env != nil {
		command.Env = env
	}
	return command.Run()
}

func runOutput(name string, args ...string) (string, error) {
	return runOutputWithEnv(nil, name, args...)
}

func runOutputWithEnv(env []string, name string, args ...string) (string, error) {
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
