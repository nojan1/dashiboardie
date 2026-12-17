package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// updProvider is an Updater whose Upgrade blocks until release is closed.
type updProvider struct {
	mu       sync.Mutex
	pending  map[string]bool
	fail     bool
	checks   atomic.Int32
	upgrades atomic.Int32
	release  chan struct{}
}

func (p *updProvider) Sources() []Source { return []Source{SourcePodman} }
func (p *updProvider) List(context.Context) ([]Service, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Service
	for _, id := range []string{"a", "b"} {
		out = append(out, Service{ID: id, Source: SourcePodman, Name: id, UpdateAvailable: p.pending[id]})
	}
	return out, nil
}
func (p *updProvider) Do(context.Context, Source, string, Action) error { return nil }
func (p *updProvider) Logs(context.Context, Source, string, int) ([]string, error) {
	return nil, nil
}
func (p *updProvider) CheckUpdates(context.Context) error {
	p.checks.Add(1)
	p.mu.Lock()
	p.pending = map[string]bool{"a": true}
	p.mu.Unlock()
	return nil
}
func (p *updProvider) Upgrade(_ context.Context, _ Source, id string) error {
	p.upgrades.Add(1)
	<-p.release
	if p.fail {
		return errors.New("rolled back")
	}
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
	return nil
}

// waitFor polls cond for up to 2s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for range 200 {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func find(t *testing.T, r *Registry, id string) Service {
	t.Helper()
	svcs, _ := r.List(context.Background())
	s, err := Find(svcs, SourcePodman, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCheckUpdates(t *testing.T) {
	p := &updProvider{}
	r := NewRegistry(p)
	if st := r.UpdateStatus(); st == nil || st.CheckedAt != nil {
		t.Fatalf("before any check: %+v", st)
	}
	if err := r.CheckUpdates(false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "check", func() bool { st := r.UpdateStatus(); return !st.Checking && st.CheckedAt != nil })
	if !find(t, r, "a").UpdateAvailable {
		t.Fatal("check result not visible: the cached list was not invalidated")
	}
	// A manual check right after is a no-op (cooldown); a forced one runs.
	r.CheckUpdates(false)
	time.Sleep(20 * time.Millisecond)
	if n := p.checks.Load(); n != 1 {
		t.Fatalf("cooldown: want 1 check, got %d", n)
	}
	r.CheckUpdates(true)
	waitFor(t, "forced check", func() bool { return p.checks.Load() == 2 })

	// No updater at all: no status, and checks are not implemented.
	plain := NewRegistry(&countingProvider{release: closed()})
	if plain.UpdateStatus() != nil {
		t.Fatal("want nil status without updaters")
	}
	if err := plain.CheckUpdates(false); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("want ErrNotImplemented, got %v", err)
	}
}

func closed() chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

func TestUpgradeLifecycle(t *testing.T) {
	p := &updProvider{pending: map[string]bool{"a": true}, release: make(chan struct{})}
	r := NewRegistry(p)
	ctx := context.Background()

	if err := r.Upgrade(ctx, SourcePodman, "b"); !errors.Is(err, ErrNoUpdate) {
		t.Fatalf("no update: want ErrNoUpdate, got %v", err)
	}
	if err := r.Upgrade(ctx, SourcePodman, "zzz"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown id: want ErrNotFound, got %v", err)
	}
	if err := r.Upgrade(ctx, SourceIncus, "a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown source: want ErrNotFound, got %v", err)
	}

	if err := r.Upgrade(ctx, SourcePodman, "a"); err != nil {
		t.Fatal(err)
	}
	if !find(t, r, "a").Upgrading {
		t.Fatal("want Upgrading while the upgrade runs")
	}
	// A second click while it runs doesn't queue another upgrade.
	if err := r.Upgrade(ctx, SourcePodman, "a"); err != nil {
		t.Fatal(err)
	}
	close(p.release)
	waitFor(t, "upgrade", func() bool { return !find(t, r, "a").Upgrading })
	if s := find(t, r, "a"); s.UpdateAvailable || s.UpgradeError != "" {
		t.Fatalf("after upgrade: %+v", s)
	}
	if n := p.upgrades.Load(); n != 1 {
		t.Fatalf("want 1 upgrade, got %d", n)
	}
}

func TestUpgradeFailure(t *testing.T) {
	p := &updProvider{pending: map[string]bool{"a": true}, release: closed(), fail: true}
	r := NewRegistry(p)
	if err := r.Upgrade(context.Background(), SourcePodman, "a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed upgrade", func() bool { return find(t, r, "a").UpgradeError != "" })
	if s := find(t, r, "a"); s.Upgrading || !s.UpdateAvailable || s.UpgradeError != "rolled back" {
		t.Fatalf("after failed upgrade: %+v", s)
	}
}
