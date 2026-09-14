package reader

import (
	"net/http"
	"strings"
)

// ---------------------------------------------------------------------
// COMPATIBILITY LAYER — not part of harb's API surface.
//
// Everything in this file exists solely to accommodate clients that
// assume they are talking to FreshRSS. It adds no capability: every
// request it accepts is rewritten onto an endpoint harb already serves
// at the origin root, and then handled by the ordinary routes. Deleting
// this file would cost harb nothing except those clients.
//
// Background. harb serves the Google Reader API at the root of its
// origin — `/accounts/ClientLogin`, `/reader/api/0/...`. That is where
// the protocol actually lives, and well-behaved clients (Reeder
// Classic, NetNewsWire) talk to it directly.
//
// FreshRSS, however, is a PHP application, and its Reader API is
// reached through a single entry-point script at `/api/greader.php`.
// Several clients — Unread most notably — hard-code that path, treating
// "FreshRSS-compatible" as "has a greader.php". They append it to
// whatever base URL the user types, so against a bare harb every
// request 404s and the account cannot be added at all.
//
// So harb answers to the prefix as well. The alternative is asking
// every user to hand-write a reverse-proxy rewrite, which is a poor
// trade for ~40 lines that funnel straight back into the real routes.
//
// Two details are load-bearing, both learned from a real client:
//
//   - Unread first probes the BARE path, `GET /api/greader.php`, with
//     no sub-path at all. A rule that only matches `/api/greader.php/*`
//     never sees this probe.
//   - That probe must not redirect. Handing it to harb's `/` yields a
//     303 to the login page, and Unread rejects the account with
//     "unable to validate, <host> responded with a redirect". It needs
//     a flat 200.
//
// No new authentication, storage, or protocol behaviour belongs here.
// If a change would give a compat client something a root-path client
// cannot get, it belongs in reader.go instead — this file only
// translates paths.
// ---------------------------------------------------------------------

// greaderCompatPrefix is FreshRSS's Reader API entry-point script, which
// FreshRSS-assuming clients append to the base URL they are given.
const greaderCompatPrefix = "/api/greader.php"

// greaderCompat wraps next with the FreshRSS entry-point compatibility
// shim described above. Requests without the prefix are passed through
// untouched, so this costs a single strings.HasPrefix on the hot path.
//
// The prefix is stripped from both Path and RawPath: the raw form is
// what the stream/contents interception reads in order to keep `//` in
// feed URLs intact, and leaving it un-stripped would desynchronise the
// two.
func greaderCompat(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !strings.HasPrefix(p, greaderCompatPrefix) {
			next.ServeHTTP(w, r)
			return
		}

		rest := strings.TrimPrefix(p, greaderCompatPrefix)

		// Guard against a near-miss such as `/api/greader.phpx/...`:
		// HasPrefix alone would match it and rewrite to a garbage
		// relative path. Only the bare path or a proper sub-path counts.
		if rest != "" && rest[0] != '/' {
			next.ServeHTTP(w, r)
			return
		}

		// Bare entry point: a client validation probe. Answer 200
		// directly — never a redirect, and never the web UI.
		if rest == "" || rest == "/" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
			return
		}

		// Anything deeper is a real API call wearing a FreshRSS costume.
		// Undress it and dispatch to the ordinary route.
		r2 := r.Clone(r.Context())
		r2.URL.Path = rest
		if r.URL.RawPath != "" {
			r2.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, greaderCompatPrefix)
		}
		next.ServeHTTP(w, r2)
	})
}
