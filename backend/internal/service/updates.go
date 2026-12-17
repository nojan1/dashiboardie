package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Image update checks and upgrades. Both are slow (they talk to registries
// and pull images), so the API starts them in the background and the
// dashboard polls the result: UpdateStatus for checks, Service.Upgrading and
// Service.UpgradeError for upgrades.
//
// Every check and upgrade, across all Updater providers, runs one at a time
// (opMu), so `podman auto-update` runs never overlap.

const (
	// checkTimeout bounds one round of CheckUpdates over all updaters.
	checkTimeout = 5 * time.Minute
	// upgradeTimeout bounds one Upgrade (pull plus restart, with rollback).
	upgradeTimeout = 15 * time.Minute
	// checkCooldown: a manual check this soon after the last one is a no-op.
	// The API is unauthenticated and checks hit registries (rate limits).
	checkCooldown = 30 * time.Second
)

// UpdateStatus describes the image update check, for the dashboard's
// "check for updates" button.
type UpdateStatus struct {
	Checking  bool       `json:"checking"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"` // last finished check
	Error     string     `json:"error,omitempty"`     // from the last check
}

type updates struct {
	opMu sync.Mutex // held while a check or upgrade runs

	mu        sync.Mutex
	checking  bool
	checkedAt time.Time
	checkErr  string
	upgrading map[string]bool   // key(src, id)
	upErr     map[string]string // key(src, id) -> last upgrade error
}

func upKey(src Source, id string) string { return string(src) + "/" + id }

func (r *Registry) updaters() []Updater {
	var out []Updater
	for _, p := range r.all {
		if u, ok := p.(Updater); ok {
			out = append(out, u)
		}
	}
	return out
}

// UpdateStatus reports the check state, or nil if no provider can check for
// updates (the dashboard then hides the button).
func (r *Registry) UpdateStatus() *UpdateStatus {
	if len(r.updaters()) == 0 {
		return nil
	}
	u := &r.upd
	u.mu.Lock()
	defer u.mu.Unlock()
	st := &UpdateStatus{Checking: u.checking, Error: u.checkErr}
	if !u.checkedAt.IsZero() {
		t := u.checkedAt
		st.CheckedAt = &t
	}
	return st
}

// CheckUpdates starts a check in the background and returns right away. It
// does nothing if a check is already running or one finished within the
// cooldown (unless force is set, as for the periodic check).
func (r *Registry) CheckUpdates(force bool) error {
	ups := r.updaters()
	if len(ups) == 0 {
		return fmt.Errorf("checking for updates: %w", ErrNotImplemented)
	}
	u := &r.upd
	u.mu.Lock()
	if u.checking || (!force && time.Since(u.checkedAt) < checkCooldown) {
		u.mu.Unlock()
		return nil
	}
	u.checking = true
	u.mu.Unlock()

	go func() {
		u.opMu.Lock()
		defer u.opMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		defer cancel()
		start := time.Now()
		var errs []error
		for _, up := range ups {
			if err := up.CheckUpdates(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		err := errors.Join(errs...)
		if err != nil {
			slog.Warn("image update check failed", "err", err)
		} else {
			slog.Info("image update check done", "duration", time.Since(start).Round(time.Millisecond))
		}
		u.mu.Lock()
		u.checking = false
		u.checkedAt = time.Now()
		u.checkErr = ""
		if err != nil {
			u.checkErr = err.Error()
		}
		u.mu.Unlock()
		r.invalidate()
	}()
	return nil
}

// StartUpdateChecks checks now and then every interval until ctx ends.
func (r *Registry) StartUpdateChecks(ctx context.Context, interval time.Duration) {
	if len(r.updaters()) == 0 {
		return
	}
	go func() {
		for {
			if err := r.CheckUpdates(true); err != nil {
				slog.Warn("image update check", "err", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	}()
}

// Upgrade queues an upgrade of one service to its newer image and returns
// once it is queued. The service must be listed with UpdateAvailable.
func (r *Registry) Upgrade(ctx context.Context, src Source, id string) error {
	p, err := r.provider(src)
	if err != nil {
		return err
	}
	up, ok := p.(Updater)
	if !ok {
		return fmt.Errorf("upgrading %s services: %w", src, ErrNotImplemented)
	}
	// Validate up front so the client gets a proper error instead of a
	// queued job that fails; the provider validates again before acting.
	svcs, _ := r.List(ctx)
	s, err := Find(svcs, src, id)
	if err != nil {
		return err
	}
	if !s.UpdateAvailable {
		return ErrNoUpdate
	}

	k := upKey(src, id)
	u := &r.upd
	u.mu.Lock()
	if u.upgrading[k] {
		u.mu.Unlock()
		return nil // already queued
	}
	if u.upgrading == nil {
		u.upgrading = map[string]bool{}
		u.upErr = map[string]string{}
	}
	u.upgrading[k] = true
	delete(u.upErr, k)
	u.mu.Unlock()
	r.invalidate()

	go func() {
		u.opMu.Lock()
		defer u.opMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), upgradeTimeout)
		defer cancel()
		start := time.Now()
		err := up.Upgrade(ctx, src, id)
		if err != nil {
			slog.Warn("upgrade failed", "source", src, "id", id, "err", err)
		} else {
			slog.Info("upgraded", "source", src, "id", id, "duration", time.Since(start).Round(time.Millisecond))
		}
		u.mu.Lock()
		delete(u.upgrading, k)
		if err != nil {
			u.upErr[k] = err.Error()
		}
		u.mu.Unlock()
		r.invalidate()
	}()
	return nil
}

// annotateUpgrades fills in Upgrading and UpgradeError on a fresh list.
func (r *Registry) annotateUpgrades(svcs []Service) {
	u := &r.upd
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.upgrading) == 0 && len(u.upErr) == 0 {
		return
	}
	for i := range svcs {
		k := upKey(svcs[i].Source, svcs[i].ID)
		svcs[i].Upgrading = u.upgrading[k]
		// An error is moot once the update is gone (e.g. applied since).
		if svcs[i].UpdateAvailable {
			svcs[i].UpgradeError = u.upErr[k]
		}
	}
}
