package reader

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kfet/harb/internal/store"
)

// The tests below pin the FreshRSS `/api/greader.php` compatibility
// shim (greadercompat.go). They are deliberately behavioural: each one
// asserts that a prefixed request behaves EXACTLY as the same request
// would at the root, which is the shim's entire contract.

// TestGReaderCompatBareProbeIsFlat200 pins the two properties a client
// validation probe depends on: the bare entry point answers 200, and it
// does not redirect. Unread rejects the account outright on a redirect,
// which is what proxying the bare path to `/` would produce.
func TestGReaderCompatBareProbe(t *testing.T) {
	_, h, _, _, _ := fixture(t)
	for _, p := range []string{"/api/greader.php", "/api/greader.php/"} {
		w := do(t, h, "GET", p, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: code=%d, want 200 (body=%s)", p, w.Code, w.Body.String())
		}
		if loc := w.Header().Get("Location"); loc != "" {
			t.Fatalf("%s: probe redirected to %q; clients reject this", p, loc)
		}
		if got := w.Body.String(); got != "OK" {
			t.Fatalf("%s: body=%q, want OK", p, got)
		}
	}
}

// TestGReaderCompatClientLogin checks the unauthenticated door works
// through the prefix — the first real call any client makes.
func TestGReaderCompatClientLogin(t *testing.T) {
	_, h, _, _, _ := fixture(t)
	body := url.Values{"Email": {"u"}, "Passwd": {"p"}}
	w := do(t, h, "POST", "/api/greader.php/accounts/ClientLogin", "", body)
	if w.Code != 200 {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Auth=") {
		t.Fatal("missing Auth token via compat prefix")
	}
}

// TestGReaderCompatAuthPreserved makes sure the shim translates paths
// and nothing else: a prefixed call with no credentials must still be
// rejected. A compat layer that accidentally bypassed auth would be a
// hole, so this is the important negative case.
func TestGReaderCompatAuthPreserved(t *testing.T) {
	_, h, tok, _, _ := fixture(t)
	const p = "/api/greader.php/reader/api/0/user-info"

	if w := do(t, h, "GET", p, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("no token: code=%d, want 401", w.Code)
	}
	if w := do(t, h, "GET", p, "bogus-token", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: code=%d, want 401", w.Code)
	}
	if w := do(t, h, "GET", p, tok, nil); w.Code != http.StatusOK {
		t.Fatalf("good token: code=%d, want 200 (body=%s)", w.Code, w.Body.String())
	}
}

// TestGReaderCompatMatchesRoot is the contract in its strongest form:
// for a spread of endpoints, the prefixed response is byte-identical to
// the root response. If the shim ever grows behaviour of its own, this
// fails.
func TestGReaderCompatMatchesRoot(t *testing.T) {
	_, h, tok, _, _ := fixture(t)
	paths := []string{
		"/reader/api/0/user-info",
		"/reader/api/0/subscription/list",
		"/reader/api/0/tag/list",
		"/reader/api/0/unread-count",
		"/status",
	}
	for _, p := range paths {
		root := do(t, h, "GET", p, tok, nil)
		compat := do(t, h, "GET", greaderCompatPrefix+p, tok, nil)
		if root.Code != compat.Code {
			t.Fatalf("%s: root code=%d compat code=%d", p, root.Code, compat.Code)
		}
		if root.Body.String() != compat.Body.String() {
			t.Fatalf("%s: body mismatch\n root=%s\ncompat=%s", p, root.Body, compat.Body)
		}
	}
}

// TestGReaderCompatStreamContentsRawPath covers the one path where the
// shim has to touch RawPath: stream/contents carries a feed URL as its
// suffix and is intercepted using the un-normalised path so `//`
// survives. Stripping Path without RawPath would desynchronise the two
// and the interception would miss.
func TestGReaderCompatStreamContentsRawPath(t *testing.T) {
	_, h, tok, op, _ := fixture(t)
	op.opml.Feeds = []store.Feed{{XMLURL: "http://ex.com//weird", Title: "W"}}

	const suffix = "/reader/api/0/stream/contents/feed/http://ex.com//weird"
	root := do(t, h, "GET", suffix, tok, nil)
	compat := do(t, h, "GET", greaderCompatPrefix+suffix, tok, nil)

	if root.Code != compat.Code {
		t.Fatalf("root code=%d compat code=%d (compat body=%s)", root.Code, compat.Code, compat.Body)
	}
	if root.Body.String() != compat.Body.String() {
		t.Fatalf("body mismatch\n root=%s\ncompat=%s", root.Body, compat.Body)
	}
}

// TestGReaderCompatStripsRawPath covers the escaped-path case: when the
// URL contains percent-encoding, net/url keeps a separate RawPath, and
// the shim must strip the prefix from both forms. Leaving RawPath
// prefixed would desynchronise it from Path and break the raw-path
// stream/contents interception.
func TestGReaderCompatStripsRawPath(t *testing.T) {
	var got *http.Request
	h := greaderCompat(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
	}))

	r := httptest.NewRequest("GET",
		greaderCompatPrefix+"/reader/api/0/stream/contents/feed/http:%2F%2Fex.com/x", nil)
	if r.URL.RawPath == "" {
		t.Fatal("precondition: expected an escaped path to populate RawPath")
	}
	h.ServeHTTP(httptest.NewRecorder(), r)

	if want := "/reader/api/0/stream/contents/feed/http://ex.com/x"; got.URL.Path != want {
		t.Fatalf("Path=%q, want %q", got.URL.Path, want)
	}
	if want := "/reader/api/0/stream/contents/feed/http:%2F%2Fex.com/x"; got.URL.RawPath != want {
		t.Fatalf("RawPath=%q, want %q", got.URL.RawPath, want)
	}
}

// TestGReaderCompatPassthrough asserts the shim is inert for every
// request that does not carry the prefix, including near-misses that
// merely resemble it. Near-misses are compared against a control
// unknown path so the assertion tracks whatever harb does with unknown
// routes, and only pins that the shim did not intervene.
func TestGReaderCompatPassthrough(t *testing.T) {
	_, h, tok, _, _ := fixture(t)

	if w := do(t, h, "GET", "/reader/api/0/user-info", tok, nil); w.Code != http.StatusOK {
		t.Fatalf("unprefixed request disturbed: code=%d", w.Code)
	}

	control := do(t, h, "GET", "/some/unknown/path", tok, nil)
	for _, p := range []string{
		"/api/greader.phpx/reader/api/0/user-info",
		"/api/greader.phpnonsense",
		"/nope/api/greader.php/reader/api/0/user-info",
	} {
		w := do(t, h, "GET", p, tok, nil)
		if w.Code != control.Code {
			t.Fatalf("%s: code=%d, want %d (same as an unknown path — the shim must not claim it)",
				p, w.Code, control.Code)
		}
	}
}

// TestGReaderCompatUnknownSubPath404s — a bogus endpoint under the
// prefix must 404 like any other unknown route, not fall through to the
// bare-probe 200.
func TestGReaderCompatUnknownSubPath(t *testing.T) {
	_, h, tok, _, _ := fixture(t)
	w := do(t, h, "GET", greaderCompatPrefix+"/reader/api/0/nonsense", tok, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("code=%d, want 404 (body=%s)", w.Code, w.Body.String())
	}
}

// TestGReaderCompatPreservesMethodAndBody guards against the shim
// dropping anything while cloning the request.
func TestGReaderCompatPreservesMethodAndBody(t *testing.T) {
	var got *http.Request
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		w.WriteHeader(http.StatusTeapot)
	})
	h := greaderCompat(next)

	body := url.Values{"s": {"user/-/state/com.google/reading-list"}}
	r := httptest.NewRequest("POST", greaderCompatPrefix+"/reader/api/0/edit-tag",
		strings.NewReader(body.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "GoogleLogin auth=tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusTeapot {
		t.Fatalf("next not reached: code=%d", w.Code)
	}
	if got.URL.Path != "/reader/api/0/edit-tag" {
		t.Fatalf("path=%q, want stripped", got.URL.Path)
	}
	if got.Method != "POST" {
		t.Fatalf("method=%q", got.Method)
	}
	if got.Header.Get("Authorization") != "GoogleLogin auth=tok" {
		t.Fatal("Authorization header lost")
	}
	_ = got.ParseForm()
	if got.PostForm.Get("s") != "user/-/state/com.google/reading-list" {
		t.Fatalf("body lost: %v", got.PostForm)
	}
}
