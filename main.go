package main

import (
	"errors"
	"os"

	"github.com/charmbracelet/huh"
	"github.com/elliottstorey/foundation/cmd"
	"github.com/elliottstorey/foundation/internal/ui"
)

func main() {
	if err := cmd.Execute(); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			os.Exit(130)
		}
		if errors.Is(err, cmd.ErrAlreadyReported) {
			os.Exit(1)
		}
		ui.Fail(err.Error())
		os.Exit(1)
	}
}
