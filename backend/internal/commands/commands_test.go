package commands

import (
	"context"
	"errors"
	"testing"

	"dashiboardie/internal/execx"
	"dashiboardie/internal/service"
)

func TestNew(t *testing.T) {
	c, err := New(nil, []string{"poweroff", "reboot"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, cmd := range c.List() {
		got = append(got, cmd.ID)
	}
	if len(got) != 2 || got[0] != "reboot" || got[1] != "poweroff" {
		t.Errorf("want the order of All, got %v", got)
	}
	if _, err := New(nil, []string{"reboot", "rm-rf"}); err == nil {
		t.Error("unknown command accepted")
	}
	if n := len((*Commands)(nil).List()); n != 0 {
		t.Errorf("nil list: %d", n)
	}
}

func TestDo(t *testing.T) {
	f := &execx.Fake{Responses: map[string]string{"systemctl reboot": ""}}
	c, err := New(f, []string{"reboot"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Do(ctx, "reboot"); err != nil || !f.Called("systemctl reboot") {
		t.Fatalf("reboot: %v %v", err, f.Calls)
	}
	// Known, but not enabled.
	if err := c.Do(ctx, "poweroff"); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("poweroff: want ErrNotFound, got %v", err)
	}
	// No commands configured at all.
	if err := (*Commands)(nil).Do(ctx, "reboot"); !errors.Is(err, service.ErrNotFound) {
		t.Errorf("nil: want ErrNotFound, got %v", err)
	}
	if len(f.Calls) != 1 {
		t.Errorf("calls: %v", f.Calls)
	}
}
