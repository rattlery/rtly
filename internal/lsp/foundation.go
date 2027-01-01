package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
)

const (
	cargoRattle = "cargo-rattle"
	noCargo     = "This is a cargo rattle project and cargo-rattle is not on PATH."
)

// foundation proves the cargo rattle project at root and gives what its messages say, as rtly's
// own report.
func (c *checker) foundation(ctx context.Context, root string) (json.RawMessage, error) {
	out, said := c.cargo(ctx, root, "rattle", "prove", "--message-format", "json")

	report, err := goals.Foundation(out)
	if err != nil {
		if said != nil {
			err = fmt.Errorf("%w: %w", err, said)
		}

		return nil, err
	}

	report.At = time.Now()

	body, err := json.Marshal(report) //nolint:musttag // rtly reads its own report
	if err != nil {
		return nil, fmt.Errorf("cargo rattle: %w", err)
	}

	return body, nil
}

// cargo runs cargo in dir. Its standard error is in the error.
func cargo(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "cargo", args...) //nolint:gosec // the arguments are ours
	cmd.Dir = dir
	cmd.WaitDelay = pipeWait

	noWindow(cmd)
	ownGroup(cmd)

	var said bytes.Buffer

	cmd.Stderr = &said

	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("cargo: %w: %s", err, strings.TrimSpace(said.String()))
	}

	return out, nil
}

// noFoundation is why the cargo rattle project is not built here, or empty.
func noFoundation() string {
	_, err := exec.LookPath(cargoRattle)
	if err != nil {
		return noCargo
	}

	return ""
}
