package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"dashiboardie/internal/commands"
	"dashiboardie/internal/execx"
)

func TestProtectRejectsCrossSite(t *testing.T) {
	f := &execx.Fake{Responses: map[string]string{"systemctl reboot": ""}}
	cmds, err := commands.New(f, []string{"reboot"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(nil, nil, nil, nil, cmds).Register(mux)
	h := Protect(mux)

	tests := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		// What a fetch() from another web site sends.
		{"cross-site", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, http.StatusForbidden},
		{"same-site subdomain", "POST", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://other.example.com"}, http.StatusForbidden},
		// Older browsers without Sec-Fetch-Site: Origin is compared with Host.
		{"foreign origin", "POST", map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"same-origin", "POST", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://dash.example.com"}, http.StatusNoContent},
		{"matching origin", "POST", map[string]string{"Origin": "https://dash.example.com"}, http.StatusNoContent},
		{"not a browser (curl)", "POST", nil, http.StatusNoContent},
		// Reads stay open; a page can't see their responses anyway.
		{"cross-site read", "GET", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusOK},
	}
	for _, tt := range tests {
		path := "/api/commands/reboot"
		if tt.method == "GET" {
			path = "/api/commands"
		}
		req := httptest.NewRequest(tt.method, "https://dash.example.com"+path, nil)
		for k, v := range tt.headers {
			req.Header.Set(k, v)
		}
		calls := len(f.Calls)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("%s: got %d, want %d", tt.name, rec.Code, tt.want)
		}
		if ran := len(f.Calls) > calls; ran != (tt.want == http.StatusNoContent) {
			t.Errorf("%s: command ran = %v", tt.name, ran)
		}
	}
}
