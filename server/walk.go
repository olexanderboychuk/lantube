package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ytItem is one video card exactly as the account's own browse pages present it. Published is a
// guess derived from YouTube's "3 days ago" text (0 for live cards); Group is the date label
// FEhistory groups its cards under.
type ytItem struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Channel   string  `json:"channel"`
	ChannelID string  `json:"channelId"`
	Thumbnail string  `json:"thumbnail"`
	Duration  float64 `json:"duration"`
	Views     int64   `json:"viewCount"`
	Published int64   `json:"published"`
	Group     string  `json:"group,omitempty"`
}

type accountState string

const (
	stateNoCookies         accountState = "no_cookies"
	stateCookiesIncomplete accountState = "cookies_incomplete"
	stateWorking           accountState = "working"
	stateCookiesRejected   accountState = "cookies_rejected"
	stateBlocked           accountState = "blocked"
	stateUnavailable       accountState = "unavailable"
)

// walkBrowse reads video cards out of both browse envelopes the account pages use (measured
// 2026-12-22): richGridRenderer.contents[].richItemRenderer.content on FEwhat_to_watch and
// FEsubscriptions, and sectionListRenderer.contents[].itemSectionRenderer.contents[] on FEhistory
// and the liked-videos page. The itemSectionRenderer header is the group its cards belong to.
func walkBrowse(body []byte) (items []ytItem, continuation string, hasSignIn bool) {
	var doc any
	if json.Unmarshal(body, &doc) != nil {
		return nil, "", false
	}
	hasSignIn = bytes.Contains(body, []byte(`"signInEndpoint"`))
	w := &browseWalker{seen: map[string]bool{}}
	w.walk(doc, "", 0)
	return w.items, w.continuation, hasSignIn
}

type browseWalker struct {
	items        []ytItem
	continuation string
	seen         map[string]bool
}

// Depth is capped: these pages are 3-12 MB trees and a nested command chain must not run away.
func (w *browseWalker) walk(node any, group string, depth int) {
	if depth > 40 {
		return
	}
	switch v := node.(type) {
	case map[string]any:
		if lk, ok := v["lockupViewModel"].(map[string]any); ok {
			if it, ok := lockupItem(lk, group); ok {
				// A subscriptions shelf (richSectionRenderer) repeats cards the grid already has.
				if key := it.ID + "\x00" + it.Group; !w.seen[key] {
					w.seen[key] = true
					w.items = append(w.items, it)
				}
			}
			return
		}
		// Two token shapes, both measured: FEwhat_to_watch/FEhistory/FEsubscriptions use
		// continuationItemRenderer, the liked-videos page uses continuationItemViewModel.
		if c, ok := v["continuationItemRenderer"].(map[string]any); ok {
			if w.continuation == "" {
				w.continuation = pathStr(c, "continuationEndpoint", "continuationCommand", "token")
			}
			return
		}
		if c, ok := v["continuationItemViewModel"].(map[string]any); ok {
			if w.continuation == "" {
				w.continuation = pathStr(c, "continuationCommand", "innertubeCommand", "continuationCommand", "token")
			}
			return
		}
		if isr, ok := v["itemSectionRenderer"].(map[string]any); ok {
			w.walk(isr["contents"], pathStr(isr, "header", "itemSectionHeaderRenderer", "title", "simpleText"), depth+1)
			return
		}
		for _, child := range v {
			w.walk(child, group, depth+1)
		}
	case []any:
		for _, child := range v {
			w.walk(child, group, depth+1)
		}
	}
}

// path reads a nested value, where a numeric key indexes into a list (commandRuns[0]).
func path(n any, keys ...string) any {
	cur := n
	for _, k := range keys {
		switch v := cur.(type) {
		case map[string]any:
			cur = v[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(v) {
				return nil
			}
			cur = v[i]
		default:
			return nil
		}
	}
	return cur
}

func pathStr(n any, keys ...string) string {
	s, _ := path(n, keys...).(string)
	return s
}

func pathSlice(n any, keys ...string) []any {
	a, _ := path(n, keys...).([]any)
	return a
}

// lockupItem keeps only real videos: a VIDEO contentType, a valid 11-char id and a
// lockupMetadataViewModel title. The two ad lockups in the captures sit inside adSlotRenderer and
// carry real video ids, but they have no contentType and their metadata is feedAdMetadataViewModel,
// so those two checks reject them. Shorts (shortsLockupViewModel, also nested in reelShelfRenderer)
// and live cards ("85 watching") are never lockupViewModel cards, so they never reach here.
// shortcut: FEhistory also renders 6 watched entries as legacy videoRenderer (all sub-minute
// hashtag Shorts); if YouTube applies that shape to regular videos they need a second collector.
func lockupItem(lk map[string]any, group string) (ytItem, bool) {
	if pathStr(lk, "contentType") != "LOCKUP_CONTENT_TYPE_VIDEO" {
		return ytItem{}, false
	}
	id := pathStr(lk, "contentId")
	if !validVideoID(id) {
		return ytItem{}, false
	}
	md := path(lk, "metadata", "lockupMetadataViewModel")
	if md == nil {
		return ytItem{}, false
	}
	it := ytItem{ID: id, Group: group, Title: pathStr(md, "title", "content")}
	if it.Title == "" {
		return ytItem{}, false
	}
	if label := pathStr(md, "image", "decoratedAvatarViewModel", "a11yLabel"); strings.HasPrefix(label, "Go to channel ") {
		it.Channel = strings.TrimPrefix(label, "Go to channel ")
	}
	if cid := pathStr(md, "image", "decoratedAvatarViewModel", "rendererContext", "commandContext", "onTap",
		"innertubeCommand", "browseEndpoint", "browseId"); validChannelID(cid) {
		it.ChannelID = cid
	}
	live := false
	for _, row := range pathSlice(md, "metadata", "contentMetadataViewModel", "metadataRows") {
		for _, part := range pathSlice(row, "metadataParts") {
			text := pathStr(part, "text", "content")
			switch {
			case text == "":
			case strings.HasSuffix(text, " watching"):
				live = true
			case viewsRe.MatchString(text):
				if it.Views == 0 {
					it.Views = parseViews(text)
				}
			case it.Published == 0 && parseAgeText(text) > 0:
				it.Published = parseAgeText(text)
			case it.Channel == "":
				it.Channel = text
			}
			// Live channels put the browseId on the byline's commandRuns, not on the avatar,
			// whose onTap is a watchEndpoint.
			if it.ChannelID == "" {
				if cid := pathStr(part, "text", "commandRuns", "0", "onTap", "innertubeCommand", "browseEndpoint", "browseId"); validChannelID(cid) {
					it.ChannelID = cid
				}
			}
		}
	}
	if live {
		return ytItem{}, false
	}
	best := -1
	for _, s := range pathSlice(lk, "contentImage", "thumbnailViewModel", "image", "sources") {
		m, _ := s.(map[string]any)
		u, _ := m["url"].(string)
		width, _ := m["width"].(float64)
		if u != "" && int(width) > best {
			best = int(width)
			it.Thumbnail = strings.SplitN(u, "?", 2)[0]
		}
	}
	for _, o := range pathSlice(lk, "contentImage", "thumbnailViewModel", "overlays") {
		for _, b := range pathSlice(o, "thumbnailBottomOverlayViewModel", "badges") {
			if d := parseDurationText(pathStr(b, "thumbnailBadgeViewModel", "text")); d > 0 && it.Duration == 0 {
				it.Duration = d
			}
		}
	}
	return it, true
}

// The vocabulary is the 560 distinct metadata parts of the real captures: counts are always
// 1.1K/1.2M/1.2B or plain digits, and only "Streamed" ever prefixes an age.
var (
	viewsRe = regexp.MustCompile(`^([\d.,]+)\s*([KMBkmb])?\s+views?$`)
	ageRe   = regexp.MustCompile(`^(?:Streamed\s+)?(\d[\d.,]*)\s+(minute|hour|day|week|month|year)s?\s+ago$`)
)

func parseViews(s string) int64 {
	m := viewsRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "k":
		f *= 1e3
	case "m":
		f *= 1e6
	case "b":
		f *= 1e9
	}
	return int64(f)
}

// parseAgeText turns YouTube's relative label into a timestamp. Months and years are the 30/365-day
// approximations, which is enough for grouping and sorting; a live or premiere label is 0.
func parseAgeText(s string) int64 {
	m := ageRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
	if err != nil {
		return 0
	}
	units := map[string]time.Duration{
		"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour,
		"week": 7 * 24 * time.Hour, "month": 30 * 24 * time.Hour, "year": 365 * 24 * time.Hour,
	}
	return time.Now().Unix() - int64(f*units[m[2]].Seconds())
}

func parseDurationText(s string) float64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) > 3 {
		return 0
	}
	var total float64
	for _, p := range parts {
		n, err := strconv.ParseFloat(p, 64)
		if err != nil || n < 0 {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// blockedMarkers are the page bodies YouTube serves instead of your feed when it decides the
// client is a bot. None of them appears in the eight real captures, so they are a cheap guard for
// the interstitials YouTube is known to serve, not something observed here.
var blockedMarkers = []string{"unusual traffic", "exceededquota", "captcha", "consent"}

// accountStateOf is the single place that decides what a browse response means, so no handler can
// show "Signed in" while YouTube is actually refusing the session. Parsed cards outrank the marker
// scan: those words appear in ordinary video titles, and cards prove the session works.
func accountStateOf(status int, body []byte, items int) accountState {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return stateBlocked
	}
	if items > 0 {
		return stateWorking
	}
	low := strings.ToLower(string(body))
	for _, m := range blockedMarkers {
		if strings.Contains(low, m) {
			return stateBlocked
		}
	}
	if bytes.Contains(body, []byte(`"signInEndpoint"`)) {
		return stateCookiesRejected
	}
	return stateUnavailable
}
