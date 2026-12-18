package mock

import (
	"context"
	"io"
	"log/slog"
	"strings"

	"dashiboardie/internal/commands"
)

// Commands offers every host command but only logs instead of running it.
func Commands() *commands.Commands {
	c, _ := commands.New(logRunner{}, commands.IDs())
	return c
}

type logRunner struct{}

func (logRunner) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	slog.Info("mock: would run", "command", strings.Join(append([]string{name}, args...), " "))
	return nil, nil
}

func (r logRunner) Combined(ctx context.Context, name string, args ...string) ([]byte, error) {
	return r.Output(ctx, name, args...)
}

func (r logRunner) Stream(ctx context.Context, name string, args ...string) (io.ReadCloser, error) {
	_, err := r.Output(ctx, name, args...)
	return io.NopCloser(strings.NewReader("")), err
}
