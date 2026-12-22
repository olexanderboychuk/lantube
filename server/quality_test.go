package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAvailableQualities(t *testing.T) {
	cases := []struct {
		name string
		info ytInfo
		want []int
	}{
		{"ladder with avc1 720 and 1080", ytInfo{Formats: []ytFormat{
			{Ext: "mp4", Vcodec: "avc1", Height: 720}, {Ext: "webm", Vcodec: "vp9", Height: 1080},
			{Ext: "mp4", Vcodec: "av01", Height: 1080}, {Ext: "m4a", Acodec: "mp4a.40.2", Height: 0},
		}}, []int{360, 720, 1080}},
		{"no m4a audio blocks HD pairs", ytInfo{Formats: []ytFormat{
			{Ext: "mp4", Vcodec: "avc1", Height: 1080}, {Ext: "webm", Acodec: "opus", Height: 0},
		}}, []int{360}},
		{"vp9-only 1080 is not offered (iPhone cannot play it)", ytInfo{Formats: []ytFormat{
			{Ext: "webm", Vcodec: "vp9", Height: 1080}, {Ext: "m4a", Acodec: "mp4a.40.2"},
		}}, []int{360}},
		{"unknown formats (old cache row) advertises all", ytInfo{}, []int{360, 720, 1080}},
	}
	for _, c := range cases {
		got := availableQualities(c.info)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v want %v", c.name, got, c.want)
			}
		}
	}
}

func TestFormatExprPerQuality(t *testing.T) {
	for _, q := range []int{360, 720, 1080} {
		expr := formatExpr(q)
		if expr == "" {
			t.Fatalf("empty expr for %d", q)
		}
	}
	if e := formatExpr(720); !strings.Contains(e, "avc1") || !strings.Contains(e, "height<=720") {
		t.Fatalf("720 expr must stay H.264: %s", e)
	}
	if e := formatExpr(1080); !strings.Contains(e, "av01") {
		t.Fatalf("1080 expr must allow AV1 fallback: %s", e)
	}
}

func TestStreamFormatFromLadder(t *testing.T) {
	info := ytInfo{ID: testID, Height: 360, Vcodec: "avc1.4D401E", Ext: "mp4", Acodec: "mp4a.40.2",
		Formats: []ytFormat{
			{FormatID: "139", Ext: "m4a", Acodec: "mp4a.40.5", Height: 0},
			{FormatID: "140", Ext: "m4a", Acodec: "mp4a.40.2", Height: 0},
			{FormatID: "230", Ext: "mp4", Vcodec: "avc1.4D401E", Height: 360, Width: 640},
			{FormatID: "134", Ext: "mp4", Vcodec: "avc1.4D401E", Height: 360, Width: 640},
			{FormatID: "137", Ext: "mp4", Vcodec: "avc1.4D4020", Height: 720, Width: 1280},
			{FormatID: "136", Ext: "mp4", Vcodec: "avc1.4D401F", Height: 1080, Width: 1920},
		}}
	f := info.streamFormat(720)
	if f.Height != 720 || f.Vcodec != "avc1.4D4020" || f.Acodec != "mp4a.40.5" {
		t.Fatalf("720: %+v", f)
	}
	if f := info.streamFormat(1080); f.Height != 1080 {
		t.Fatalf("1080: %+v", f)
	}
	// ladder without the tier (AV1-only 1080) still describes what is served
	av1 := ytInfo{ID: testID, Height: 360, Ext: "mp4", Vcodec: "avc1", Acodec: "mp4a.40.2",
		Formats: []ytFormat{{FormatID: "399", Ext: "mp4", Vcodec: "av01.0.12M.08", Height: 1080}}}
	if f := av1.streamFormat(1080); f.Height != 1080 || !strings.HasPrefix(f.Vcodec, "av01") {
		t.Fatalf("av1 fallback: %+v", f)
	}
	// old rows without a ladder keep the legacy description
	old := ytInfo{ID: testID, Height: 360, Width: 640, Ext: "mp4", Vcodec: "avc1.4D401E", Acodec: "mp4a.40.2"}
	if f := old.streamFormat(360); f.Height != 360 || f.Vcodec != "avc1.4D401E" {
		t.Fatalf("legacy: %+v", f)
	}
	// ladder above the request describes the smallest variant actually served
	tiny := ytInfo{ID: testID, Formats: []ytFormat{
		{Ext: "mp4", Vcodec: "avc1.4D401F", Height: 480}, {Ext: "mp4", Vcodec: "vp09", Height: 720},
	}}
	if f := tiny.streamFormat(360); f.Height != 480 {
		t.Fatalf("floor pick: %+v, want 480", f)
	}
}

func TestQualityIsolation(t *testing.T) {
	store := newTestStore(t)
	calls := setupFake(t, []byte("payload"), nil, testID)

	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}

	w := get("/api/videos/" + testID + "?quality=720")
	if w.Code != 200 {
		t.Fatalf("720 video: status %d body %s", w.Code, w.Body.String())
	}
	if *calls != 1 {
		t.Fatalf("calls = %d, want 1", *calls)
	}
	var resp videoResp
	if json.Unmarshal(w.Body.Bytes(), &resp) != nil {
		t.Fatal(w.Body.String())
	}
	if len(resp.Qualities) != 3 { // fake has no Formats -> all tiers advertised
		t.Fatalf("qualities = %v, want [360 720 1080]", resp.Qualities)
	}
	if _, err := os.Stat(filepath.Join(videosDir, testID+".720.mp4")); err != nil {
		t.Fatalf("720 file missing: %v", err)
	}

	if w = get("/api/videos/" + testID + "?quality=720"); w.Code != 200 || *calls != 1 {
		t.Fatalf("repeat 720: status %d calls %d, want cached", w.Code, *calls)
	}
	if w = get("/api/videos/" + testID); w.Code != 200 || *calls != 2 {
		t.Fatalf("360 after 720: status %d calls %d, want separate 360 download", w.Code, *calls)
	}
	if w = get("/api/stream/" + testID + "?quality=720"); w.Code != 200 || w.Body.String() != "payload" {
		t.Fatalf("720 stream: status %d", w.Code)
	}
	if _, ok := store.cachedFile(testID, 720); !ok {
		t.Fatal("video_files row missing")
	}
	if w = get("/api/videos/" + testID + "?quality=480"); w.Code != 400 || *calls != 2 {
		t.Fatalf("bad quality: status %d calls %d, want 400 without download", w.Code, *calls)
	}
	// HD-only metadata anchor keeps continue-watching working
	seed := newTestStore(t)
	if err := seed.putVideo(testID, mustJSON(testID, "HD only"), ""); err != nil {
		t.Fatal(err)
	}
	if err := seed.putFile(testID, 720, filepath.Join(videosDir, testID+".720.mp4")); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.db.Exec(`INSERT INTO history(video_id, position, updated_at) VALUES(?,?,?)`, testID, 5.0, 1); err != nil {
		t.Fatal(err)
	}
	if list := seed.continueWatching(5); len(list) != 1 || list[0].Title != "HD only" {
		t.Fatalf("continue watching with meta-only row: %+v", list)
	}
}

func mustJSON(id, title string) []byte {
	b, _ := json.Marshal(ytInfo{ID: id, Title: title})
	return b
}

// A video whose ladder tops out at 360p must not get a duplicate "720" file,
// and its stored meta must stop advertising 720/1080.
func TestPhantomQualityFallsBackTo360(t *testing.T) {
	store := newTestStore(t)
	oldDir, oldMax, oldFn, oldMetaFn := videosDir, cacheMaxBytes, downloadFn, metaFn
	cacheMaxBytes = 1500 << 20
	videosDir = t.TempDir()
	downloadFn = func(id string, quality int) (ytInfo, string, error) {
		suffix := ""
		if quality != 360 {
			suffix = "." + strconv.Itoa(quality)
		}
		path := filepath.Join(videosDir, id+suffix+".mp4")
		if err := os.WriteFile(path, []byte("best-available"), 0o644); err != nil {
			t.Error(err)
		}
		return ytInfo{ID: id, Title: "caps at 360", Duration: 100, Formats: []ytFormat{
			{Ext: "mp4", Vcodec: "avc1", Height: 360}, {Ext: "m4a", Acodec: "mp4a.40.2"},
		}}, path, nil
	}
	t.Cleanup(func() { videosDir, cacheMaxBytes, downloadFn, metaFn = oldDir, oldMax, oldFn, oldMetaFn })
	metaFn = func(id string) (ytInfo, error) { // mp4 mode, ladder caps at 360
		return ytInfo{ID: id, Title: "caps at 360", Duration: 100, Formats: []ytFormat{
			{Ext: "mp4", Vcodec: "avc1", Height: 360}, {Ext: "mp4", Acodec: "mp4a.40.2"},
		}}, nil
	}

	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}

	if w := get("/api/videos/" + testID); w.Code != 200 { // seed the 360 tier
		t.Fatalf("360 seed: %d", w.Code)
	}
	w := get("/api/videos/" + testID + "?quality=720")
	if w.Code != 200 {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var resp videoResp
	if json.Unmarshal(w.Body.Bytes(), &resp) != nil {
		t.Fatal(w.Body.String())
	}
	if len(resp.Qualities) != 1 || resp.Qualities[0] != 360 {
		t.Fatalf("qualities = %v, want [360] only", resp.Qualities)
	}
	if _, ok := store.cachedFile(testID, 720); ok {
		t.Fatal("phantom 720 row recorded for a 360-only video")
	}
	_, path, ok := store.cachedVideo(testID)
	if !ok || path != filepath.Join(videosDir, testID+".mp4") {
		t.Fatalf("existing 360 file not kept: %s ok=%v", path, ok)
	}
	if _, err := os.Stat(filepath.Join(videosDir, testID+".720.mp4")); !os.IsNotExist(err) {
		t.Error("fallback 720 duplicate not discarded")
	}
	if w = get("/api/videos/" + testID); w.Code != 200 {
		t.Fatalf("360 after adoption: %d", w.Code)
	}
	if json.Unmarshal(w.Body.Bytes(), &resp) != nil || len(resp.Qualities) != 1 {
		t.Fatalf("cached 360 response qualities = %v, want [360]", resp.Qualities)
	}
}

// An HD-capable download must refresh stored metadata so chips become accurate.
func TestMetaRefreshOnHDDownload(t *testing.T) {
	store := newTestStore(t)
	oldDir, oldMax, oldFn, oldMetaFn := videosDir, cacheMaxBytes, downloadFn, metaFn
	cacheMaxBytes = 1500 << 20
	videosDir = t.TempDir()
	hdLadder := []ytFormat{
		{Ext: "mp4", Vcodec: "avc1", Height: 720}, {Ext: "m4a", Acodec: "mp4a.40.2"},
	}
	downloadFn = func(id string, quality int) (ytInfo, string, error) {
		suffix := ""
		if quality != 360 {
			suffix = "." + strconv.Itoa(quality)
		}
		path := filepath.Join(videosDir, id+suffix+".mp4")
		if err := os.WriteFile(path, []byte("payload"), 0o644); err != nil {
			t.Error(err)
		}
		return ytInfo{ID: id, Title: "ladder", Duration: 100, Formats: hdLadder}, path, nil
	}
	t.Cleanup(func() { videosDir, cacheMaxBytes, downloadFn, metaFn = oldDir, oldMax, oldFn, oldMetaFn })
	metaFn = func(id string) (ytInfo, error) { // mp4 mode, ladder reaches 720
		return ytInfo{ID: id, Title: "ladder", Duration: 100, Formats: hdLadder}, nil
	}

	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		newMux(store).ServeHTTP(w, r)
		return w
	}

	if w := get("/api/videos/" + testID); w.Code != 200 { // seeds meta
		t.Fatal(w.Code)
	}
	if w := get("/api/videos/" + testID + "?quality=720"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, ok := store.cachedFile(testID, 720); !ok {
		t.Fatal("720 row missing after HD download")
	}
	meta, ok := store.videoMeta(testID)
	if !ok || len(meta.Formats) != 2 {
		t.Fatalf("meta not refreshed from HD extraction: %+v", meta)
	}
	if w := get("/api/videos/" + testID + "?quality=1080"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, ok := store.cachedFile(testID, 1080); ok {
		t.Fatal("1080 downloaded although ladder only reaches 720")
	}
	if _, path, ok := store.cachedVideo(testID); !ok || path != filepath.Join(videosDir, testID+".mp4") {
		t.Fatalf("360 file disturbed by phantom 1080: %s ok=%v", path, ok)
	}
	if _, err := os.Stat(filepath.Join(videosDir, testID+".1080.mp4")); !os.IsNotExist(err) {
		t.Error("phantom 1080 download not discarded")
	}
}
