package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
)

var (
	BrandStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#60A5FA"})
	SectionStyle = lipgloss.NewStyle().Bold(true)
	headerStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#60A5FA"})
	mutedStyle   = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#9CA3AF"})
	okStyle      = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#4ADE80"})
	warnStyle    = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"})
	errStyle     = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F87171"})
	boxStyle     = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#D1D5DB", Dark: "#4B5563"}).
			Padding(0, 1).
			MarginLeft(2)
	tipStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, false, true).
			BorderForeground(lipgloss.AdaptiveColor{Light: "#1D4ED8", Dark: "#60A5FA"}).
			PaddingLeft(1)
)

type DetailedError struct {
	Summary string
	Hint    string
	Details string
}

func (err *DetailedError) Error() string {
	return err.Summary
}

func NewDetailedError(summary string, hint string, details string) error {
	return &DetailedError{
		Summary: strings.TrimSpace(summary),
		Hint:    strings.TrimSpace(hint),
		Details: strings.TrimSpace(details),
	}
}

func ShowError(err error) {
	var detailed *DetailedError
	if !errors.As(err, &detailed) {
		Fail(err.Error())
		return
	}

	Fail(detailed.Summary)
	if detailed.Hint != "" {
		fmt.Fprintln(os.Stderr, "  "+mutedStyle.Render(detailed.Hint))
	}
	if detailed.Details == "" {
		return
	}

	if IsInteractive() {
		fmt.Fprintln(os.Stderr)
		showDetails, promptErr := PromptConfirm("Show details?", false)
		if promptErr != nil || !showDetails {
			return
		}
		fmt.Fprintln(os.Stderr, boxStyle.Render(LastLines(detailed.Details, 40)))
		return
	}

	fmt.Fprintln(os.Stderr, boxStyle.Render(LastLines(detailed.Details, 30)))
}

func LastLines(text string, maxLines int) string {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return ""
	}
	lines := strings.Split(cleaned, "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return "...\n" + strings.Join(lines[len(lines)-maxLines:], "\n")
}

func IsInteractive() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func IsStdoutTTY() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func KeyText(key string) string {
	return headerStyle.Render(key)
}

func Info(message string) {
	fmt.Println(message)
}

func Step(message string) {
	fmt.Println(headerStyle.Render("›") + " " + message)
}

func Muted(message string) {
	fmt.Println(mutedStyle.Render(message))
}

func MutedString(message string) string {
	return mutedStyle.Render(message)
}

func Success(message string) {
	fmt.Println(okStyle.Render("✓") + " " + message)
}

func Warn(message string) {
	fmt.Println(warnStyle.Render("!") + " " + message)
}

func Fail(message string) {
	fmt.Fprintln(os.Stderr, errStyle.Render("✗")+" "+message)
}

func Heading(title string) {
	fmt.Println(BrandStyle.Render(title))
}

func Tip(title string, command string) {
	content := mutedStyle.Render("Tip: " + title)
	if command != "" {
		content += "\n" + command
	}
	fmt.Println(tipStyle.Render(content))
}

func TipStderr(title string, command string) {
	content := mutedStyle.Render("Tip: " + title)
	if command != "" {
		content += "\n" + command
	}
	fmt.Fprintln(os.Stderr, tipStyle.Render(content))
}

func StatusText(status string) string {
	switch strings.ToLower(status) {
	case "running", "healthy":
		return okStyle.Render("● " + status)
	case "starting", "restarting", "empty":
		return warnStyle.Render("● " + status)
	case "stopped", "exited", "unhealthy", "error", "dead", "missing":
		return errStyle.Render("● " + status)
	default:
		return mutedStyle.Render("○ " + status)
	}
}

func RatioText(running int, total int) string {
	label := fmt.Sprintf("%d/%d running", running, total)
	if total == 0 {
		return mutedStyle.Render("○ 0 services")
	}
	if running == total {
		return okStyle.Render("● " + label)
	}
	if running > 0 {
		return warnStyle.Render("● " + label)
	}
	return errStyle.Render("● " + label)
}

func PromptInput(title string, placeholder string, defaultValue string) (string, error) {
	value := defaultValue
	field := huh.NewInput().Title(title).Value(&value)
	if placeholder != "" {
		field = field.Placeholder(placeholder)
	}
	if err := huh.NewForm(huh.NewGroup(field)).Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func PromptSelect(title string, options []string) (string, error) {
	if len(options) == 0 {
		return "", fmt.Errorf("no options available")
	}

	var huhOptions []huh.Option[string]
	for _, option := range options {
		huhOptions = append(huhOptions, huh.NewOption(option, option))
	}

	selected := options[0]
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title(title).
				Options(huhOptions...).
				Value(&selected),
		),
	)
	if err := form.Run(); err != nil {
		return "", err
	}
	return selected, nil
}

func PromptMultiSelect(title string, options []string) ([]string, error) {
	if len(options) == 0 {
		return nil, fmt.Errorf("no options available")
	}

	var huhOptions []huh.Option[string]
	for _, option := range options {
		huhOptions = append(huhOptions, huh.NewOption(option, option))
	}

	var selected []string
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title(title).
				Options(huhOptions...).
				Value(&selected),
		),
	)
	if err := form.Run(); err != nil {
		return nil, err
	}
	return selected, nil
}

func PromptConfirm(title string, defaultYes bool) (bool, error) {
	confirmed := defaultYes
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title(title).
				Value(&confirmed),
		),
	)
	if err := form.Run(); err != nil {
		return false, err
	}
	return confirmed, nil
}

func VisibleWidth(text string) int {
	return lipgloss.Width(text)
}

func PadRight(text string, width int) string {
	padding := width - lipgloss.Width(text)
	if padding <= 0 {
		return text
	}
	return text + strings.Repeat(" ", padding)
}

func PrintTable(headers []string, rows [][]string) {
	widths := make([]int, len(headers))
	for index, header := range headers {
		widths[index] = len(header)
	}
	for _, row := range rows {
		for index, cell := range row {
			width := lipgloss.Width(cell)
			if index < len(widths) && width > widths[index] {
				widths[index] = width
			}
		}
	}

	var headerParts []string
	for index, header := range headers {
		headerParts = append(headerParts, fmt.Sprintf("%-*s", widths[index], strings.ToUpper(header)))
	}
	fmt.Println(headerStyle.Render(strings.Join(headerParts, "   ")))

	for _, row := range rows {
		parts := make([]string, len(headers))
		for index := range headers {
			cell := ""
			if index < len(row) {
				cell = row[index]
			}
			padding := widths[index] - lipgloss.Width(cell)
			if padding < 0 {
				padding = 0
			}
			parts[index] = cell + strings.Repeat(" ", padding)
		}
		fmt.Println(strings.Join(parts, "   "))
	}
}
