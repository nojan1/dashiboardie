// Package mock provides in-memory providers for frontend development
// (enable with -mock), so the UI can be exercised without podman, incus,
// etc. on the dev machine. All() returns one fake provider per real source.
package mock

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"dashiboardie/internal/service"
)

type Provider struct {
	src  service.Source
	mu   sync.Mutex
	svcs []service.Service
	// newImages are the IDs a check finds an update for; badImages fail to
	// upgrade (as when podman rolls back).
	newImages, badImages map[string]bool
}

func ptr[T any](v T) *T { return &v }

func ago(d time.Duration) *time.Time {
	t := time.Now().Add(-d).Truncate(time.Second)
	return &t
}

func metrics(cpu float64, memMiB uint64) *service.Metrics {
	return &service.Metrics{CPUPercent: ptr(cpu), MemoryBytes: ptr(memMiB << 20)}
}

// All returns a fake provider for every real source.
func All() []service.Provider {
	return []service.Provider{
		withImages(newProvider(service.SourceQuadlet,
			service.Service{ID: "jellyfin", Name: "jellyfin", Status: service.StatusRunning, Unit: "jellyfin.service", Metrics: metrics(3.2, 512), URL: "https://jellyfin.example.com", StartedAt: ago(26 * time.Hour), Restarts: ptr(0), UpdateAvailable: true},
		), []string{"jellyfin"}, nil),
		withImages(newProvider(service.SourcePodman,
			service.Service{ID: "redis", Name: "redis", Status: service.StatusRunning, Metrics: metrics(0.4, 24), Ports: []int{8081, 6379}, StartedAt: ago(9 * 24 * time.Hour), Restarts: ptr(0)},
			service.Service{ID: "bazarr", Name: "bazarr", Status: service.StatusRunning, Metrics: metrics(1.1, 180), URL: "http://bazarr.home", StartedAt: ago(14 * time.Minute), Restarts: ptr(4), UpdateAvailable: true},
		), []string{"redis", "bazarr"}, []string{"bazarr"}),
		newProvider(service.SourceIncus,
			service.Service{ID: "dev-vm", Name: "dev-vm", Status: service.StatusStopped},
			service.Service{ID: "homeassistant", Name: "homeassistant", Status: service.StatusRunning, Address: "192.168.1.104", StartedAt: ago(41 * 24 * time.Hour)},
		),
		newProvider(service.SourceNixOS,
			service.Service{ID: "builder", Name: "builder", Status: service.StatusRunning, StartedAt: ago(3 * time.Hour), Restarts: ptr(0)},
		),
		newProvider(service.SourceSystemd,
			service.Service{ID: "nginx.service", Name: "nginx", Status: service.StatusRunning, Unit: "nginx.service", URL: "https://nginx.example.com/status", StartedAt: ago(5*24*time.Hour + 3*time.Hour), Restarts: ptr(0)},
			service.Service{ID: "backup.service", Name: "backup", Status: service.StatusFailed, Unit: "backup.service", Restarts: ptr(0)},
			// Duplicate of the Quadlet above; the registry should hide it.
			service.Service{ID: "jellyfin.service", Name: "jellyfin", Status: service.StatusRunning, Unit: "jellyfin.service"},
		),
	}
}

func newProvider(src service.Source, svcs ...service.Service) *Provider {
	for i := range svcs {
		svcs[i].Source = src
	}
	return &Provider{src: src, svcs: svcs}
}

// withImages makes a provider check for and apply image updates (Updater),
// like podman does.
func withImages(p *Provider, newer, bad []string) *Updating {
	p.newImages, p.badImages = map[string]bool{}, map[string]bool{}
	for _, id := range newer {
		p.newImages[id] = true
	}
	for _, id := range bad {
		p.badImages[id] = true
	}
	return &Updating{p}
}

// Updating is a mock provider that implements service.Updater.
type Updating struct{ *Provider }

// CheckUpdates pretends to ask a registry, then flags every newImages ID.
func (p *Updating) CheckUpdates(ctx context.Context) error {
	if err := sleep(ctx, 2*time.Second); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.svcs {
		p.svcs[i].UpdateAvailable = p.newImages[p.svcs[i].ID]
	}
	return nil
}

// Upgrade pretends to pull and restart; badImages IDs fail and keep their
// pending update, like a podman rollback.
func (p *Updating) Upgrade(ctx context.Context, _ service.Source, id string) error {
	if err := sleep(ctx, 4*time.Second); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.svcs {
		s := &p.svcs[i]
		if s.ID != id {
			continue
		}
		if !s.UpdateAvailable {
			return service.ErrNoUpdate
		}
		if p.badImages[id] {
			return fmt.Errorf("restart with the new image failed for %s; podman rolled back to the previous image", id)
		}
		s.UpdateAvailable = false
		s.Status = service.StatusRunning
		s.StartedAt = ago(0)
		delete(p.newImages, id) // up to date now
		return nil
	}
	return service.ErrNotFound
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (p *Provider) Sources() []service.Source { return []service.Source{p.src} }

func (p *Provider) List(ctx context.Context) ([]service.Service, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]service.Service(nil), p.svcs...), nil
}

func (p *Provider) Do(ctx context.Context, _ service.Source, id string, action service.Action) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.svcs {
		if p.svcs[i].ID != id {
			continue
		}
		switch action {
		case service.ActionStart, service.ActionRestart:
			p.svcs[i].Status = service.StatusRunning
		case service.ActionStop:
			p.svcs[i].Status = service.StatusStopped
		}
		return nil
	}
	return service.ErrNotFound
}

func (p *Provider) Logs(ctx context.Context, _ service.Source, id string, lines int) ([]string, error) {
	now := time.Now()
	n := min(lines, 20)
	out := make([]string, n)
	for i := range n {
		ts := now.Add(time.Duration(i-n) * time.Second).Format(time.RFC3339)
		out[i] = fmt.Sprintf("%s %s: mock log line %d", ts, id, i+1)
	}
	return out, nil
}

// FollowLogs emits the backlog, then a new line every second.
func (p *Provider) FollowLogs(ctx context.Context, src service.Source, id string, lines int) (io.ReadCloser, error) {
	backlog, err := p.Logs(ctx, src, id, lines)
	if err != nil {
		return nil, err
	}
	return fakeStream(ctx, id, backlog), nil
}

func fakeStream(ctx context.Context, name string, backlog []string) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		for _, l := range backlog {
			if _, err := fmt.Fprintln(pw, l); err != nil {
				return
			}
		}
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for i := 1; ; i++ {
			select {
			case <-ctx.Done():
				pw.Close()
				return
			case now := <-tick.C:
				if _, err := fmt.Fprintf(pw, "%s %s: live line %d\n", now.Format(time.RFC3339), name, i); err != nil {
					return // reader closed
				}
			}
		}
	}()
	return pr
}
