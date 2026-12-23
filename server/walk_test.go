package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fixtures reproduce the shape the real account returns (measured 2026-12-22): a card is a
// lockupViewModel under richItemRenderer (home, subscriptions) or directly under
// itemSectionRenderer (history, liked), with its text in metadataRows[].metadataParts[].
func lockup(id, contentType, title, badge, channel, chanID string, parts ...string) map[string]any {
	var rows [][]string
	for _, p := range parts {
		rows = append(rows, []string{p})
	}
	return lockupRows(id, contentType, title, badge, channel, chanID, rows)
}

// lockupRows takes the row grouping the real pages use: history shares a row between the byline and
// the view count, home and liked split them.
func lockupRows(id, contentType, title, badge, channel, chanID string, rows [][]string) map[string]any {
	var rowVMs []any
	for _, parts := range rows {
		var ps []any
		for _, p := range parts {
			ps = append(ps, map[string]any{"text": map[string]any{"content": p}})
		}
		rowVMs = append(rowVMs, map[string]any{"metadataParts": ps})
	}
	cm := map[string]any{
		"title":    map[string]any{"content": title},
		"metadata": map[string]any{"contentMetadataViewModel": map[string]any{"metadataRows": rowVMs}},
	}
	if chanID != "" {
		onTap := map[string]any{"innertubeCommand": map[string]any{"browseEndpoint": map[string]any{"browseId": chanID}}}
		cm["image"] = map[string]any{"decoratedAvatarViewModel": map[string]any{
			"a11yLabel":       "Go to channel " + channel,
			"rendererContext": map[string]any{"commandContext": map[string]any{"onTap": onTap}},
		}}
	}
	lk := map[string]any{"contentId": id, "metadata": map[string]any{"lockupMetadataViewModel": cm}}
	if contentType != "" {
		lk["contentType"] = contentType
	}
	ti := map[string]any{}
	if badge != "" {
		ti["overlays"] = []any{map[string]any{"thumbnailBottomOverlayViewModel": map[string]any{
			"badges": []any{map[string]any{"thumbnailBadgeViewModel": map[string]any{"text": badge}}}}}}
	}
	if len(id) == 11 {
		ti["image"] = map[string]any{"sources": []any{
			map[string]any{"url": "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg?sqp=x", "width": 168, "height": 94},
			map[string]any{"url": "https://i.ytimg.com/vi/" + id + "/maxresdefault.jpg", "width": 1280, "height": 720},
		}}
	}
	if len(ti) > 0 {
		lk["contentImage"] = map[string]any{"thumbnailViewModel": ti}
	}
	return map[string]any{"lockupViewModel": lk}
}

// video is a real video card: VIDEO contentType, a11y byline, 12:34 badge, two thumbnail sources.
func video(id, title, channel, chanID string, parts ...string) map[string]any {
	return lockup(id, "LOCKUP_CONTENT_TYPE_VIDEO", title, "12:34", channel, chanID, parts...)
}

func richGrid(cards ...any) map[string]any {
	var contents []any
	for _, c := range cards {
		contents = append(contents, map[string]any{"richItemRenderer": map[string]any{"content": c}})
	}
	return browse(map[string]any{"richGridRenderer": map[string]any{"contents": contents}})
}

func section(header string, cards ...any) map[string]any {
	isr := map[string]any{"contents": cards}
	if header != "" {
		isr["header"] = map[string]any{"itemSectionHeaderRenderer": map[string]any{"title": map[string]any{"simpleText": header}}}
	}
	return map[string]any{"itemSectionRenderer": isr}
}

func sections(secs ...any) map[string]any {
	return browse(map[string]any{"sectionListRenderer": map[string]any{"contents": secs}})
}

func browse(content map[string]any) map[string]any {
	return map[string]any{"contents": map[string]any{"twoColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
		map[string]any{"tabRenderer": map[string]any{"content": content}}}}}}
}

func jsonBytes(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWalkBrowseCards(t *testing.T) {
	body := jsonBytes(t, richGrid(
		video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views", "2 weeks ago"),
		lockup("M7lc1UVf-VE", "LOCKUP_CONTENT_TYPE_VIDEO", "Example title 2", "1:02:03", "", "",
			"Example channel 2", "1.2M views", "Streamed 3 days ago"),
	))
	items, cont, hasSignIn := walkBrowse(body)
	if cont != "" || hasSignIn {
		t.Errorf("continuation = %q, hasSignIn = %v, want empty/false", cont, hasSignIn)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2: %+v", len(items), items)
	}
	first := items[0]
	if first.ID != "aqz-KE-bpKQ" || first.Title != "Example title 1" || first.Channel != "Example channel 1" ||
		first.ChannelID != "UCQADpHK-8V8IiyspG0g708w" || first.Duration != 754 || first.Views != 10_000_000 {
		t.Errorf("items[0] = %+v", first)
	}
	if first.Thumbnail != "https://i.ytimg.com/vi/aqz-KE-bpKQ/maxresdefault.jpg" {
		t.Errorf("items[0].Thumbnail = %q, want the widest source without its query", first.Thumbnail)
	}
	second := items[1]
	if second.ID != "M7lc1UVf-VE" || second.Channel != "Example channel 2" || second.Duration != 3723 ||
		second.Views != 1_200_000 || second.ChannelID != "" {
		t.Errorf("items[1] = %+v, want the metadata byline as Channel and no ChannelID", second)
	}
	for i, age := range []time.Duration{14 * 24 * time.Hour, 3 * 24 * time.Hour} {
		want := int64(age / time.Second)
		if got := time.Now().Unix() - items[i].Published; got < want-120 || got > want+120 {
			t.Errorf("items[%d].Published = %d, want %ds ago (off by %d)", i, items[i].Published, want, got-want)
		}
	}
}

func TestWalkBrowseAcceptsHistoryShape(t *testing.T) {
	body := jsonBytes(t, sections(
		section("", video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "1.2M views")),
		section("", video("M7lc1UVf-VE", "Example title 2", "Example channel 2", "UCNsYL1LP-13NqVzl7WCN0LQ", "100K views")),
	))
	items, _, _ := walkBrowse(body)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2 out of the itemSectionRenderer envelope: %+v", len(items), items)
	}
	if items[0].ID != "aqz-KE-bpKQ" || items[1].ID != "M7lc1UVf-VE" {
		t.Errorf("ids = %q, %q", items[0].ID, items[1].ID)
	}
	if items[0].Views != 1_200_000 || items[1].Views != 100_000 {
		t.Errorf("views = %d, %d, want 1200000, 100000", items[0].Views, items[1].Views)
	}
	if items[0].Group != "" {
		t.Errorf("items[0].Group = %q, want empty for a headerless section", items[0].Group)
	}
}

func TestWalkBrowseDateGroups(t *testing.T) {
	body := jsonBytes(t, sections(
		section("Nov 18", video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "1.2M views"),
			video("M7lc1UVf-VE", "Example title 2", "Example channel 2", "UCNsYL1LP-13NqVzl7WCN0LQ", "100K views")),
		section("Nov 6", video("t3Xlv_kDDu0", "Example title 3", "Example channel 3", "UCDhAp-uACdeTwxdALl6xr0w", "232 views")),
		section("Today", video("pcvBDUWxfDs", "Example title 4", "Example channel 4", "UCaG46iXKzvelZaQczrua1DA", "17M views")),
	))
	items, _, _ := walkBrowse(body)
	if len(items) != 4 {
		t.Fatalf("items = %d, want 4", len(items))
	}
	want := []string{"Nov 18", "Nov 18", "Nov 6", "Today"}
	for i, w := range want {
		if items[i].Group != w {
			t.Errorf("items[%d].Group = %q, want %q", i, items[i].Group, w)
		}
	}
}

func TestWalkBrowseIgnoresNonVideos(t *testing.T) {
	body := jsonBytes(t, richGrid(
		video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views", "2 weeks ago"),
		map[string]any{"shortsLockupViewModel": map[string]any{"onTap": map[string]any{}}},
		lockup("RD1234567890123", "LOCKUP_CONTENT_TYPE_PLAYLIST", "Example playlist", "", "Example channel 1", "", "Playlist"),
		map[string]any{"adSlotRenderer": map[string]any{"adSlotMetadata": map[string]any{"slotId": "1"}}},
		map[string]any{"lockupViewModel": map[string]any{
			"contentId": "M7lc1UVf-VE",
			"metadata":  map[string]any{"feedAdMetadataViewModel": map[string]any{"adBadge": map[string]any{"text": "Sponsored"}}}}},
		video("sh0rt-id", "Too short an id", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "5 views"),
		lockup("pcvBDUWxfDs", "LOCKUP_CONTENT_TYPE_VIDEO", "Example live", "LIVE", "Example channel live", "UCQADpHK-8V8IiyspG0g708w", "85 watching"),
	))
	items, _, _ := walkBrowse(body)
	if len(items) != 1 {
		t.Fatalf("items = %d, want only the real video: %+v", len(items), items)
	}
	if items[0].ID != "aqz-KE-bpKQ" {
		t.Errorf("items[0].ID = %q, want aqz-KE-bpKQ", items[0].ID)
	}
	noThumb := video("Bpk3Zl8G0-U", "Example title 2", "Example channel 2", "UC4yv7nCVHHmi1PiQk_VVifg", "94K views", "3 days ago")
	delete(noThumb["lockupViewModel"].(map[string]any)["contentImage"].(map[string]any)["thumbnailViewModel"].(map[string]any), "image")
	items, _, _ = walkBrowse(jsonBytes(t, richGrid(noThumb)))
	if len(items) != 1 || items[0].Thumbnail != "" {
		t.Errorf("items = %+v, want the card kept with an empty Thumbnail", items)
	}
	if len(items) == 1 && items[0].Duration != 754 {
		t.Errorf("items[0].Duration = %v, want 754 from the badge", items[0].Duration)
	}
}

// TestWalkBrowseDedupesShelfRepeats: the subscriptions page repeats shelf cards the grid already
// showed, while history repeats a video on purpose, once per date it was watched.
func TestWalkBrowseDedupesShelfRepeats(t *testing.T) {
	card := video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views", "2 weeks ago")
	shelf := map[string]any{"richSectionRenderer": map[string]any{"content": map[string]any{
		"richShelfRenderer": map[string]any{"contents": []any{card}},
	}}}
	grid := map[string]any{"contents": map[string]any{"twoColumnBrowseResultsRenderer": map[string]any{"tabs": []any{
		map[string]any{"tabRenderer": map[string]any{"content": map[string]any{"richGridRenderer": map[string]any{"contents": []any{
			map[string]any{"richItemRenderer": map[string]any{"content": card}},
			shelf,
		}}}}}},
	}}}
	if items, _, _ := walkBrowse(jsonBytes(t, grid)); len(items) != 1 {
		t.Errorf("items = %d, want the shelf repeat dropped: %+v", len(items), items)
	}
	twice := jsonBytes(t, sections(section("Nov 18", card), section("Nov 6", card)))
	if items, _, _ := walkBrowse(twice); len(items) != 2 {
		t.Errorf("items = %d, want one per date group: %+v", len(items), items)
	}
}

func TestWalkBrowseRowShapes(t *testing.T) {
	hist := lockupRows("aqz-KE-bpKQ", "LOCKUP_CONTENT_TYPE_VIDEO", "Example title 1", "12:34", "", "",
		[][]string{{"Example channel 1", "1.2M views"}})
	home := lockupRows("M7lc1UVf-VE", "LOCKUP_CONTENT_TYPE_VIDEO", "Example title 2", "12:34", "", "",
		[][]string{{"Example channel 2"}, {"10M views", "2 weeks ago"}})
	items, _, _ := walkBrowse(jsonBytes(t, sections(section("Nov 18", hist), section("Nov 6", home))))
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2: %+v", len(items), items)
	}
	if items[0].Channel != "Example channel 1" || items[0].Views != 1_200_000 {
		t.Errorf("items[0] = %+v, want the shared row to give both Channel and Views", items[0])
	}
	if items[1].Channel != "Example channel 2" || items[1].Views != 10_000_000 || items[1].Published == 0 {
		t.Errorf("items[1] = %+v", items[1])
	}
}

// TestWalkBrowseLiveChannelByline: a live channel's avatar opens the stream, so the browseId is on
// the byline's commandRuns instead (measured on 10 FEsubscriptions cards).
func TestWalkBrowseLiveChannelByline(t *testing.T) {
	card := lockup("JtnJxFfu-7k", "LOCKUP_CONTENT_TYPE_VIDEO", "Example title 3", "LIVE", "Example channel 3", "",
		"Example channel 3", "1.2M views")
	rows := card["lockupViewModel"].(map[string]any)["metadata"].(map[string]any)["lockupMetadataViewModel"].(map[string]any)["metadata"].(map[string]any)["contentMetadataViewModel"].(map[string]any)["metadataRows"].([]any)
	first := rows[0].(map[string]any)["metadataParts"].([]any)[0].(map[string]any)
	first["text"] = map[string]any{"content": "Example channel 3", "commandRuns": []any{
		map[string]any{"onTap": map[string]any{"innertubeCommand": map[string]any{
			"browseEndpoint": map[string]any{"browseId": "UCrcfRtdHb11YJEloTSaOYvw"}}}}}}
	items, _, _ := walkBrowse(jsonBytes(t, richGrid(card)))
	if len(items) != 1 {
		t.Fatalf("items = %d, want the live channel's video kept: %+v", len(items), items)
	}
	if items[0].ChannelID != "UCrcfRtdHb11YJEloTSaOYvw" || items[0].Channel != "Example channel 3" {
		t.Errorf("items[0] = %+v, want the channelId from the byline commandRuns", items[0])
	}
}

func TestWalkBrowseContinuationViewModel(t *testing.T) {
	body := jsonBytes(t, sections(section("",
		video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views"),
		map[string]any{"continuationItemViewModel": map[string]any{
			"continuationCommand": map[string]any{"innertubeCommand": map[string]any{
				"continuationCommand": map[string]any{"token": "CONT-B"}}}}})))
	_, cont, _ := walkBrowse(body)
	if cont != "CONT-B" {
		t.Errorf("continuation = %q, want CONT-B from the viewmodel shape the liked page uses", cont)
	}
}

func TestWalkBrowseContinuation(t *testing.T) {
	body := jsonBytes(t, richGrid(
		video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views"),
		map[string]any{"continuationItemRenderer": map[string]any{
			"continuationEndpoint": map[string]any{"continuationCommand": map[string]any{"token": "CONT-A", "request": "CONTINUE_REQUEST"}}}}))
	items, cont, _ := walkBrowse(body)
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	if cont != "CONT-A" {
		t.Errorf("continuation = %q, want CONT-A", cont)
	}
}

func TestWalkBrowseSignInPrompt(t *testing.T) {
	body := jsonBytes(t, browse(map[string]any{"richGridRenderer": map[string]any{"contents": []any{
		map[string]any{"richItemRenderer": map[string]any{"content": map[string]any{
			"callToActionViewModel": map[string]any{"impliedEndpoint": map[string]any{"signInEndpoint": map[string]any{}}}}}}}}}))
	items, _, hasSignIn := walkBrowse(body)
	if len(items) != 0 {
		t.Errorf("items = %d, want 0 from the anonymous shell", len(items))
	}
	if !hasSignIn {
		t.Error("hasSignIn = false, want true for a body with signInEndpoint")
	}
}

func TestWalkBrowseMalformed(t *testing.T) {
	for _, body := range []string{"", "not json", "null", "[]"} {
		items, cont, hasSignIn := walkBrowse([]byte(body))
		if len(items) != 0 || cont != "" || hasSignIn {
			t.Errorf("walkBrowse(%q) = %d items, %q, %v, want nothing", body, len(items), cont, hasSignIn)
		}
	}
}

func TestAccountStateOf(t *testing.T) {
	clean := jsonBytes(t, richGrid(video("aqz-KE-bpKQ", "Example title 1", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views")))
	signIn := jsonBytes(t, map[string]any{"triggers": map[string]any{"signInEndpoint": map[string]any{}}})
	bodies := map[string][]byte{
		"unusual traffic": []byte(`{"alerts":[{"alertRenderer":{"text":{"content":"Unusual traffic from your computer network"}}}]}`),
		"quota":           []byte(`{"error":{"code":"ExceededQuota","message":"Quota exceeded"}}`),
		"captcha":         []byte(`{"x":"please enter captcha to continue"}`),
		"consent":         []byte(`{"x":"redirected to consent.youtube.com"}`),
	}
	type stateCase struct {
		name   string
		status int
		body   []byte
		items  int
		want   accountState
	}
	cases := []stateCase{
		{"401", 401, clean, 0, stateBlocked},
		{"403", 403, clean, 0, stateBlocked},
		{"429", 429, clean, 0, stateBlocked},
		{"sign in prompt", 200, signIn, 0, stateCookiesRejected},
		{"working", 200, clean, 3, stateWorking},
		{"marker text with cards", 200, jsonBytes(t, richGrid(video("aqz-KE-bpKQ", "Captcha consent and unusual traffic", "Example channel 1", "UCQADpHK-8V8IiyspG0g708w", "10M views"))), 1, stateWorking},
		{"signed in, nothing parsed", 200, clean, 0, stateUnavailable},
		{"malformed", 200, []byte("{not json"), 0, stateUnavailable},
		{"transport failure", 0, nil, 0, stateUnavailable},
	}
	for name, body := range bodies {
		cases = append(cases, stateCase{name, 200, body, 0, stateBlocked})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := accountStateOf(tc.status, tc.body, tc.items); got != tc.want {
				t.Errorf("accountStateOf(%d, %d items) = %s, want %s", tc.status, tc.items, got, tc.want)
			}
		})
	}
}

func TestParseAgeText(t *testing.T) {
	cases := []struct {
		text string
		age  time.Duration
	}{
		{"3 minutes ago", 3 * time.Minute},
		{"2 hours ago", 2 * time.Hour},
		{"1 day ago", 24 * time.Hour},
		{"2 weeks ago", 14 * 24 * time.Hour},
		{"8 months ago", 8 * 30 * 24 * time.Hour},
		{"7 years ago", 7 * 365 * 24 * time.Hour},
		{"Streamed 5 days ago", 5 * 24 * time.Hour},
	}
	for _, tc := range cases {
		got := parseAgeText(tc.text)
		if got == 0 {
			t.Errorf("parseAgeText(%q) = 0, want a timestamp", tc.text)
			continue
		}
		want := int64(tc.age / time.Second)
		if d := time.Now().Unix() - got; d < want-120 || d > want+120 {
			t.Errorf("parseAgeText(%q) = %d, want %ds ago (off by %d)", tc.text, got, want, d-want)
		}
	}
	for _, s := range []string{"", "Streamed live 2 days ago", "Premiered 4 hours ago", "1.2M views", "Nov 18", "85 watching", "Today"} {
		if got := parseAgeText(s); got != 0 {
			t.Errorf("parseAgeText(%q) = %d, want 0", s, got)
		}
	}
}

func TestParseDurationText(t *testing.T) {
	cases := map[string]float64{"12:34": 754, "1:02:03": 3723, "8:12:47": 29567, "0:30": 30, "LIVE": 0, "": 0, "watching": 0, "1:2:3:4": 0}
	for text, want := range cases {
		if got := parseDurationText(text); got != want {
			t.Errorf("parseDurationText(%q) = %v, want %v", text, got, want)
		}
	}
}

// TestWalkBrowseRealCaptures is the shape regression against the real signed-in pages the walker
// was written for. It runs only where the gitignored live captures exist, so the suite stays
// portable. Counts are the lockupViewModel cards of each page: history renders 6 more watched
// entries as legacy videoRenderer (sub-minute Shorts) that the walker does not collect.
func TestWalkBrowseRealCaptures(t *testing.T) {
	cases := []struct {
		file   string
		items  int
		groups bool
	}{
		{"FEwhat_to_watch_auth_sapisid_secure.json", 20, false},
		{"FEhistory_auth_sapisid_secure.json", 161, true},
		{"FEsubscriptions_auth_sapisid_secure.json", 104, false},
		{"VLLL_auth_sapisid_secure.json", 100, false},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "live", tc.file))
			if err != nil {
				t.Skip("no live capture")
			}
			items, cont, hasSignIn := walkBrowse(raw)
			if hasSignIn {
				t.Error("a signed-in page reported a signInEndpoint")
			}
			if len(items) != tc.items {
				t.Errorf("items = %d, want %d", len(items), tc.items)
			}
			if cont == "" {
				t.Error("continuation = empty, want the captured page's token")
			}
			seen := map[string]bool{}
			groups := map[string]int{}
			for _, it := range items {
				if !validVideoID(it.ID) {
					t.Errorf("bad id %q", it.ID)
				}
				if it.Title == "" {
					t.Errorf("card %s has no title", it.ID)
				}
				key := it.ID + "\x00" + it.Group
				if seen[key] {
					t.Errorf("card %s appears twice in group %q", it.ID, it.Group)
				}
				seen[key] = true
				if tc.groups && it.Group == "" {
					t.Errorf("card %s has no date group", it.ID)
				}
				if !tc.groups && it.Group != "" {
					t.Errorf("card %s has group %q, want none", it.ID, it.Group)
				}
				if it.ChannelID == "" && !strings.Contains(it.Channel, " and ") {
					t.Errorf("card %s (%q) lost its channelId", it.ID, it.Channel)
				}
				groups[it.Group]++
			}
			if tc.groups && len(groups) < 30 {
				t.Errorf("groups = %d, want the captured page's 35 date labels", len(groups))
			}
		})
	}
}
