package cli

import (
	"fmt"
	"io"

	"github.com/aptnrg007/AgentPulse/internal/config"
)

// promptStorage says whether prompt text is being stored, for status and
// install: an upgrade must not start storing it silently.
func promptStorage(cfg config.Config) string {
	if cfg.Capture.Prompts {
		return "stored, with secrets redacted (config.toml: capture.prompts = false to stop)"
	}
	return "not stored"
}

// notePromptStorage tells the user after install what happens to prompts.
func notePromptStorage(out io.Writer) error {
	home, err := config.Home()
	if err != nil {
		return err
	}
	// On error this is what the hook uses too, which stores no content.
	cfg, _ := config.Load(home)
	_, err = fmt.Fprintln(out, "Prompts:", promptStorage(cfg))
	return err
}
