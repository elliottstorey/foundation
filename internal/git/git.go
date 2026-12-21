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

func Clone(repoURL string, branch string, destinationDir string) error {
	if err := os.MkdirAll(filepath.Dir(destinationDir), 0755); err != nil {
		return err
	}
	args := []string{"clone", "--depth", "1"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, repoURL, destinationDir)
	return runStreaming("git", args, nil)
}

func CurrentSHA(repoDir string) (string, error) {
	return runOutput("git", "-C", repoDir, "rev-parse", "--short", "HEAD")
}

func FetchAndCheckUpdate(repoDir string, branch string) (bool, string, error) {
	fetchArgs := []string{"-C", repoDir, "fetch", "--depth", "1", "origin"}
	if branch != "" {
		fetchArgs = append(fetchArgs, branch)
	}
	if _, err := runOutput("git", fetchArgs...); err != nil {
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
	command := exec.Command(name, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return "", fmt.Errorf("%s %s failed: %s", name, strings.Join(args, " "), message)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}
