// Package commands offers a fixed set of host-wide commands, such as
// rebooting, for the dashboard's command palette.
//
// The API is unauthenticated, so clients only ever name a command; what runs
// is defined here, and which commands are offered at all is configured.
package commands

import (
	"context"
	"fmt"
	"log/slog"

	"dashiboardie/internal/execx"
	"dashiboardie/internal/service"
)

type Command struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Confirm asks the UI to have the user confirm before running it.
	Confirm bool `json:"confirm"`
	argv    []string
}

// All lists every known command, in the order the UI shows them.
var All = []Command{
	{
		ID:          "reset-failed",
		Label:       "Clear failed units",
		Description: "Forget the failed state of all units (systemctl reset-failed).",
		argv:        []string{"systemctl", "reset-failed"},
	},
	{
		ID:          "reboot",
		Label:       "Reboot",
		Description: "Restart the machine. The dashboard is unreachable until it is back up.",
		Confirm:     true,
		argv:        []string{"systemctl", "reboot"},
	},
	{
		ID:          "poweroff",
		Label:       "Power off",
		Description: "Shut the machine down. It has to be turned on again by hand or Wake-on-LAN.",
		Confirm:     true,
		argv:        []string{"systemctl", "poweroff"},
	},
}

// IDs returns the IDs of All, the default selection.
func IDs() []string {
	ids := make([]string, len(All))
	for i, c := range All {
		ids[i] = c.ID
	}
	return ids
}

type Commands struct {
	Run  execx.Runner
	list []Command
}

// New offers the commands with the given IDs, in the order of All.
func New(run execx.Runner, ids []string) (*Commands, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	c := &Commands{Run: run}
	for _, cmd := range All {
		if want[cmd.ID] {
			c.list = append(c.list, cmd)
			delete(want, cmd.ID)
		}
	}
	for id := range want {
		return nil, fmt.Errorf("unknown command %q", id)
	}
	return c, nil
}

func (c *Commands) List() []Command {
	if c == nil || c.list == nil {
		return []Command{}
	}
	return c.list
}

// Do runs the command with the given ID.
func (c *Commands) Do(ctx context.Context, id string) error {
	for _, cmd := range c.List() {
		if cmd.ID == id {
			// Logged first: a reboot may not leave time to log afterwards.
			slog.Info("running host command", "command", id)
			_, err := c.Run.Output(ctx, cmd.argv[0], cmd.argv[1:]...)
			return err
		}
	}
	return service.ErrNotFound
}
