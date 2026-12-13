package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestURLAliasKey(t *testing.T) {
	same := [][2]string{
		{"https://www.penny-arcade.com/comic/2026/05/15/adjacency", "https://ext.penny-arcade.com/comic/2026/05/15/adjacency"},
		{"https://dash.penny-arcade.com/news/post/x", "http://WWW.penny-arcade.com/news/post/x/"},
		{"https://simonwillison.net/2026/Aug/5/x/", "https://simonwillison.net/2026/Aug/5/x/#atom-everything"},
		{"https://example.com/?p=1", "https://www.example.com/?p=1"},
	}
	for _, p := range same {
		a, b := URLAliasKey(p[0]), URLAliasKey(p[1])
		if a == "" || a != b {
			t.Errorf("%q vs %q: keys %q %q, want equal non-empty", p[0], p[1], a, b)
		}
	}
	diff := [][2]string{
		{"https://www.penny-arcade.com/comic/2026/05/15/adjacency", "https://www.penny-arcade.com/news/post/2026/05/15/adjacency"},
		{"https://example.com/?p=1", "https://example.com/?p=2"},
		{"https://alice.github.io/post", "https://bob.github.io/post"}, // PSL private suffix
	}
	for _, p := range diff {
		if a, b := URLAliasKey(p[0]), URLAliasKey(p[1]); a == b {
			t.Errorf("%q vs %q: same key %q", p[0], p[1], a)
		}
	}
	for _, g := range []string{"", "9.7227935", "tag:x,2026:1", "https://example.com/", "mailto:a@b", "http://"} {
		if k := URLAliasKey(g); k != "" {
			t.Errorf("URLAliasKey(%q) = %q, want empty", g, k)
		}
	}
}

func TestAssignEntryHashesForFeed_HostAliasMapsToStored(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const fh = "feed1"
	now := time.Now().UTC()
	first := []Entry{{GUID: "https://www.penny-arcade.com/comic/a", Link: "https://www.penny-arcade.com/comic/a", Title: "A", Published: now}}
	if err := s.AssignEntryHashesForFeed(fh, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendEntries(fh, first); err != nil {
		t.Fatal(err)
	}
	again := []Entry{
		{GUID: "https://ext.penny-arcade.com/comic/a", Link: "https://ext.penny-arcade.com/comic/a", Title: "A", Published: now},
		{GUID: "https://dash.penny-arcade.com/comic/b", Title: "B", Published: now},
		{GUID: "https://www.penny-arcade.com/comic/b#frag", Title: "B", Published: now},
		{GUID: "https://www.penny-arcade.com/news/post/a", Title: "A", Published: now},
	}
	if err := s.AssignEntryHashesForFeed(fh, again); err != nil {
		t.Fatal(err)
	}
	if again[0].Hash != first[0].Hash {
		t.Errorf("host variant got %s, want stored %s", again[0].Hash, first[0].Hash)
	}
	if again[1].Hash != again[2].Hash {
		t.Errorf("in-batch variants differ: %s %s", again[1].Hash, again[2].Hash)
	}
	if again[3].Hash == first[0].Hash {
		t.Error("distinct path collapsed")
	}
	added, err := s.AppendEntries(fh, again)
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 2 {
		t.Errorf("added %d entries, want 2 (b, news/post/a)", len(added))
	}
}

func TestMigrateIdentity_CollapsesHostAliases(t *testing.T) {
	dir := t.TempDir()
	fdir := filepath.Join(dir, "entries", "feed1")
	if err := os.MkdirAll(fdir, 0o755); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	mk := func(g string, fetched time.Time) Entry {
		return Entry{GUID: g, Link: g, Title: "A", Published: t0, FetchedAt: fetched,
			Hash: EntryHash(g, g, "A", t0), FeedHash: "feed1"}
	}
	old := mk("https://www.penny-arcade.com/comic/a", t0)
	dup := mk("https://ext.penny-arcade.com/comic/a", t0.Add(time.Hour))
	f, err := os.Create(filepath.Join(fdir, "current.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{old, dup} {
		b, _ := json.Marshal(e)
		f.Write(append(b, '\n'))
	}
	f.Close()
	// An older-version marker must not gate the new migration.
	os.WriteFile(filepath.Join(dir, identityMarkerName), []byte(`{"version":"0.19.0"}`), 0o644)
	os.WriteFile(filepath.Join(dir, "read.log"), []byte("2026-05-02T00:00:00Z r "+dup.Hash+"\n"), 0o644)

	rep, err := MigrateIdentity(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Skipped || rep.Totals.IntendedCollapses != 1 {
		t.Fatalf("skipped=%v collapses=%d, want false/1", rep.Skipped, rep.Totals.IntendedCollapses)
	}
	if rep.HashRemap[dup.Hash] != old.Hash {
		t.Errorf("dup remapped to %s, want oldest %s", rep.HashRemap[dup.Hash], old.Hash)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.IndexedEntries("feed1"); len(got) != 1 || got[0].Hash != old.Hash {
		t.Fatalf("entries after migrate: %+v", got)
	}
	if !s.EntryState(old.Hash).Read {
		t.Error("read state not carried to survivor")
	}
	if rep2, err := MigrateIdentity(dir, false); err != nil || !rep2.Skipped {
		t.Errorf("second run: skipped=%v err=%v, want skipped", rep2 != nil && rep2.Skipped, err)
	}
}

func TestIdentityMarkerPresent_UnreadableMarkerDoesNotGate(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, identityMarkerName), []byte("not json"), 0o644)
	if done, err := identityMarkerPresent(dir); err != nil || done {
		t.Errorf("done=%v err=%v, want false/nil", done, err)
	}
}

func TestIdentityMarkerPresent_ReadError(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, identityMarkerName), 0o755) // EISDIR on read
	if _, err := identityMarkerPresent(dir); err == nil {
		t.Error("want error reading a directory marker")
	}
}

func TestRemapStateLog_OpenError(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	os.WriteFile(f, nil, 0o644)
	if err := remapStateLog(filepath.Join(f, "read.log"), nil, "u", nil); err == nil {
		t.Error("want ENOTDIR error")
	}
}
