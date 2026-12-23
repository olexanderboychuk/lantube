package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveBrowseProbe is not part of the suite: it runs only when YTCOOKIES names a real jar and
// YTPROBE_DIR names a directory, and writes the raw signed-in pages that TestWalkBrowseRealCaptures
// reads back from server/testdata/live. Re-run it when YouTube changes the page shapes.
func TestLiveBrowseProbe(t *testing.T) {
	path := os.Getenv("YTCOOKIES")
	if path == "" {
		t.Skip("YTCOOKIES not set")
	}
	jar, err := readCookieJar(path)
	if err != nil {
		t.Skipf("readCookieJar: %v", err)
	}
	dir := os.Getenv("YTPROBE_DIR")
	if dir == "" {
		t.Skip("YTPROBE_DIR not set")
	}
	t.Logf("jar: %d cookies, logged in %v, sid set %v", jar.Auth.Count, jar.Auth.LoggedIn, jar.Auth.SID != "")

	for _, id := range []string{"FEwhat_to_watch", "FEhistory", "FEsubscriptions", "VLLL"} {
		start := time.Now()
		raw, status, err := ytBrowse(context.Background(), jar, id, "", "")
		elapsed := time.Since(start)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		if err := json.Unmarshal(raw, &map[string]any{}); err != nil {
			t.Errorf("%s: body is not JSON (status %d, %d bytes)", id, status, len(raw))
			continue
		}
		if err := os.WriteFile(dir+"/"+id+".json", raw, 0o600); err != nil {
			t.Error(err)
		}
		t.Logf("%s: status %d, %d bytes in %s", id, status, len(raw), elapsed.Round(time.Millisecond))
		for _, k := range []string{"signInEndpoint", "lockupViewModel", "videoRenderer", "reelItemRenderer",
			"continuationItemRenderer", "collapsableSectionRenderer", "itemSectionRenderer", "richItemRenderer", "lockup"} {
			t.Logf("   %-24s %d", k, strings.Count(string(raw), `"`+k+`"`))
		}
		for _, k := range []string{"lockupViewModel", "continuationItemRenderer", "signInEndpoint"} {
			if sk := skeletonOfFirst(raw, k); sk != "" {
				t.Logf("   %s shape: %s", k, sk)
			}
		}
	}
}

// skeletonOfFirst renders the key tree of the first object stored under key, with
// strings truncated, so a fixture can be authored from the real shape.
func skeletonOfFirst(raw []byte, key string) string {
	var doc any
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	var found any
	var scan func(n any) bool
	scan = func(n any) bool {
		switch v := n.(type) {
		case map[string]any:
			if inner, ok := v[key]; ok {
				found = inner
				return true
			}
			for _, child := range v {
				if scan(child) {
					return true
				}
			}
		case []any:
			for _, child := range v {
				if scan(child) {
					return true
				}
			}
		}
		return false
	}
	if !scan(doc) || found == nil {
		return ""
	}
	out, err := json.Marshal(trim(found, 5))
	if err != nil {
		return ""
	}
	return string(out)
}

func trim(v any, depth int) any {
	switch t := v.(type) {
	case map[string]any:
		if depth <= 0 {
			return "..."
		}
		m := map[string]any{}
		for k, child := range t {
			m[k] = trim(child, depth-1)
		}
		return m
	case []any:
		if len(t) == 0 {
			return []any{}
		}
		return []any{trim(t[0], depth-1), len(t)}
	case string:
		if len(t) > 44 {
			return t[:44] + "…"
		}
		return t
	}
	return v
}
