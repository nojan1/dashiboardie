package podman

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"dashiboardie/internal/service"
)

// Image updates use `podman auto-update`. Only containers with an
// auto-update policy (Quadlet `AutoUpdate=registry` or `local`, or the
// io.containers.autoupdate label) that are run by a systemd unit are
// considered: podman applies an update by restarting that unit.
//
// CheckUpdates runs it with --dry-run, which compares images without pulling.
// Upgrade runs it for real, narrowed to one service with --filter, so podman
// pulls (policy registry), restarts the unit, and rolls back to the old image
// if the restart fails.
//
// The service registry decides when these run (periodically, on request) and
// makes sure only one runs at a time.

// updateSet holds which units and containers have an update pending.
type updateSet struct {
	units      map[string]bool // systemd unit (Quadlets)
	containers map[string]bool // container name
}

// autoUpdateEntry is one element of `podman auto-update --format json`.
type autoUpdateEntry struct {
	Unit          string `json:"Unit"`
	ContainerName string `json:"ContainerName"`
	// "pending" in a dry run when an update exists; otherwise "true",
	// "false" or "failed" (the restart failed and podman rolled back).
	Updated string `json:"Updated"`
}

func (p *Provider) currentUpdates() updateSet {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.updates
}

// CheckUpdates runs one dry-run update check and stores the result.
func (p *Provider) CheckUpdates(ctx context.Context) error {
	entries, err := p.autoUpdate(ctx, "--dry-run")
	if err != nil {
		return err
	}
	set := updateSet{units: map[string]bool{}, containers: map[string]bool{}}
	for _, e := range entries {
		if e.Updated != "pending" {
			continue
		}
		if e.Unit != "" {
			set.units[e.Unit] = true
		}
		if e.ContainerName != "" {
			set.containers[e.ContainerName] = true
		}
	}
	p.mu.Lock()
	p.updates = set
	p.mu.Unlock()
	return nil
}

func (p *Provider) autoUpdate(ctx context.Context, args ...string) ([]autoUpdateEntry, error) {
	args = append(append([]string{"auto-update"}, args...), "--format", "json")
	out, err := p.run.Output(ctx, "podman", args...)
	if err != nil {
		return nil, err
	}
	return parseAutoUpdate(out)
}

func parseAutoUpdate(out []byte) ([]autoUpdateEntry, error) {
	if strings.TrimSpace(string(out)) == "" {
		return nil, nil // no matching auto-update-enabled containers
	}
	var entries []autoUpdateEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("parse podman auto-update: %w", err)
	}
	return entries, nil
}

// upgradeFilter narrows `podman auto-update` to one service: by the unit
// label for Quadlets (which covers every container of a .pod or .kube unit
// and survives the container being recreated since the check), and by exact
// name for other containers.
func upgradeFilter(s service.Service) string {
	if s.Source == service.SourceQuadlet {
		return "label=PODMAN_SYSTEMD_UNIT=" + s.Unit
	}
	return "name=^" + regexp.QuoteMeta(s.ID) + "$"
}

// Upgrade applies the pending image update of one Quadlet or container.
func (p *Provider) Upgrade(ctx context.Context, src service.Source, id string) error {
	s, err := p.find(ctx, src, id)
	if err != nil {
		return err
	}
	if !s.UpdateAvailable {
		return service.ErrNoUpdate
	}
	entries, err := p.autoUpdate(ctx, "--filter", upgradeFilter(s))
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("podman auto-update found no matching container; is it running?")
	}
	var failed []string
	for _, e := range entries {
		if e.Updated == "failed" {
			failed = append(failed, e.ContainerName)
		}
	}
	if len(failed) > 0 {
		// The update stays pending: podman is back on the old image.
		return fmt.Errorf("restart with the new image failed for %s; podman rolled back to the previous image",
			strings.Join(failed, ", "))
	}

	// Updated is "true", or "false" if it was already up to date (e.g.
	// podman-auto-update.timer got there first). Nothing is pending now.
	p.mu.Lock()
	defer p.mu.Unlock()
	set := updateSet{units: maps.Clone(p.updates.units), containers: maps.Clone(p.updates.containers)}
	for _, e := range entries {
		delete(set.units, e.Unit)
		delete(set.containers, e.ContainerName)
	}
	if s.Source == service.SourceQuadlet {
		delete(set.units, s.Unit)
	} else {
		delete(set.containers, s.ID)
	}
	p.updates = set
	return nil
}
