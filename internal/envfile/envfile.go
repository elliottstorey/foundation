package envfile

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strings"
)

func Read(filePath string) (map[string]string, error) {
	values := make(map[string]string)

	file, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return values, nil
		}
		return nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		values[strings.TrimSpace(key)] = value
	}
	return values, scanner.Err()
}

func Write(filePath string, values map[string]string) error {
	keys := SortedKeys(values)
	var builder strings.Builder
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(values[key])
		builder.WriteByte('\n')
	}
	return os.WriteFile(filePath, []byte(builder.String()), 0600)
}

func SortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func ParsePair(pair string) (string, string, error) {
	key, value, found := strings.Cut(pair, "=")
	key = strings.TrimSpace(key)
	if !found || key == "" {
		return "", "", fmt.Errorf("invalid env var %q: expected KEY=VALUE", pair)
	}
	if strings.ContainsAny(key, " \t\n") {
		return "", "", fmt.Errorf("invalid env var key %q: must not contain whitespace", key)
	}
	return key, value, nil
}
