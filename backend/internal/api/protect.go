package api

import "net/http"

// Protect rejects cross-site POSTs (and other non-GET/HEAD/OPTIONS requests).
//
// The API has no authentication: whoever the reverse proxy lets in may use
// it. Without this, any web page open in such a browser could make it send
// a POST here (a "simple" no-cors request needs no preflight) and stop
// services or power off the host. Go's CrossOriginProtection uses the
// browser's Sec-Fetch-Site header, falling back to comparing Origin with
// Host. Requests without either header (curl, scripts) are not from a
// browser and pass, as do the dashboard's own same-origin requests.
func Protect(h http.Handler) http.Handler {
	return http.NewCrossOriginProtection().Handler(h)
}
