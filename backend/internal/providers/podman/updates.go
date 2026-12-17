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
	// "pending" in a dry run when an update exists. Otherwise "true",
	// "false" (already up to date), or a failure: podman 6 reports
	// "rolled back" when the restart failed and the old image is back, and
	// its docs mention "failed".
	Updated string `json:"Updated"`
}

func (p *Provider) currentUpdates() updateSet {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.updates
}

// CheckUpdates runs one dry-run update check and stores the result. When
// podman fails on some containers but still reports the others (e.g. one
// with an auto-update label but no PODMAN_SYSTEMD_UNIT), their result is
// stored and the error is still returned, so the dashboard shows both.
func (p *Provider) CheckUpdates(ctx context.Context) error {
	entries, err := p.autoUpdate(ctx, "--dry-run")
	if entries == nil && err != nil {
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
	return err
}

// autoUpdate runs `podman auto-update` with JSON output. podman exits
// non-zero if any container fails, but still prints the report for the
// rest; those entries are returned along with the error (nil if the report
// is missing or unreadable).
func (p *Provider) autoUpdate(ctx context.Context, args ...string) ([]autoUpdateEntry, error) {
	args = append(append([]string{"auto-update"}, args...), "--format", "json")
	out, runErr := p.run.Output(ctx, "podman", args...)
	entries, err := parseAutoUpdate(out)
	if runErr != nil {
		if err != nil || len(entries) == 0 {
			return nil, runErr
		}
		return entries, runErr
	}
	return entries, err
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
	// Only "true" and "false" (already up to date, e.g. podman-auto-update.timer
	// got there first) are successes. Anything else means the update did not
	// happen and stays pending.
	var failed []string
	for _, e := range entries {
		if e.Updated != "true" && e.Updated != "false" {
			failed = append(failed, fmt.Sprintf("%s (%s)", e.ContainerName, e.Updated))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("the new image did not start; podman reported %s, so the previous image is running again",
			strings.Join(failed, ", "))
	}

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
