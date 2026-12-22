package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// YouTube channel ids are UC + 22 base64url characters.
var channelIDRe = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)

func validChannelID(s string) bool { return channelIDRe.MatchString(s) }

var (
	ytHostRe      = regexp.MustCompile(`^(?:www\.|m\.)?youtube\.com$`)
	channelPathRe = regexp.MustCompile(`^/channel/(UC[A-Za-z0-9_-]{22})/?$`)
	handlePathRe  = regexp.MustCompile(`^/@[A-Za-z0-9._-]{3,40}$`)
	userPathRe    = regexp.MustCompile(`^/user/[A-Za-z0-9._-]{2,40}/?$`)
	cPathRe       = regexp.MustCompile(`^/c/[A-Za-z0-9._-]{2,40}/?$`)
	bareHandleRe  = regexp.MustCompile(`^@[A-Za-z0-9._-]{3,40}$`)
)

type channelTarget struct {
	id  string // resolved channel id ("" when yt-dlp resolution is needed)
	url string // validated youtube.com channel page URL
}

// parseChannelInput accepts a UC… id, a youtube.com /channel/ /user/ /c/ /@handle
// URL or a bare @handle. Anything else is rejected; validated strings are passed
// to yt-dlp as fixed arguments, never through a shell.
func parseChannelInput(raw string) (channelTarget, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return channelTarget{}, errors.New("channel link, @name or UC… id required")
	}
	if validChannelID(s) {
		return channelTarget{id: s}, nil
	}
	if bareHandleRe.MatchString(s) {
		return channelTarget{url: "https://www.youtube.com/" + s}, nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !ytHostRe.MatchString(u.Host) {
		return channelTarget{}, errors.New("not a youtube.com channel link")
	}
	if m := channelPathRe.FindStringSubmatch(u.Path); m != nil {
		return channelTarget{id: m[1]}, nil
	}
	if handlePathRe.MatchString(u.Path) || userPathRe.MatchString(u.Path) || cPathRe.MatchString(u.Path) {
		return channelTarget{url: "https://" + u.Host + u.Path}, nil
	}
	return channelTarget{}, errors.New("not a channel page (expected /channel/, /@name, /user/ or /c/)")
}

// resolveChannel maps a channel page URL to its UC… id via one yt-dlp run.
func resolveChannel(pageURL string) (id, title string, err error) {
	ytdlpMu.Lock()
	defer ytdlpMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "yt-dlp",
		"-J", "--flat-playlist", "--playlist-items", "1", "--no-warnings",
		pageURL,
	)
	out, err := cmd.Output()
	if err != nil {
		msg := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", "", fmt.Errorf("yt-dlp channel lookup failed: %s", msg)
	}
	var o struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		ChannelID string `json:"channel_id"`
		Entries   []struct {
			ChannelID string `json:"channel_id"`
			Channel   string `json:"channel"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(out, &o); err != nil {
		return "", "", fmt.Errorf("parse channel lookup: %w", err)
	}
	id = o.ChannelID
	if id == "" {
		id = o.ID
	}
	if id == "" && len(o.Entries) > 0 {
		id = o.Entries[0].ChannelID
		title = o.Entries[0].Channel
	}
	if !validChannelID(id) {
		return "", "", errors.New("could not resolve a channel id from that link")
	}
	if title == "" {
		title = o.Title
	}
	return id, title, nil
}

// rssFeed parses YouTube's channel Atom feed (media: and yt: namespaces are
// matched by local name).
type rssFeed struct {
	Title   string `xml:"title"`
	Entries []struct {
		Published string `xml:"published"`
		VideoID   string `xml:"videoId"`
		Title     string `xml:"title"`
		Group     struct {
			Thumb struct {
				URL string `xml:"url,attr"`
			} `xml:"thumbnail"`
			Community struct {
				Stats struct {
					Views string `xml:"views,attr"`
				} `xml:"statistics"`
			} `xml:"community"`
		} `xml:"group"`
	} `xml:"entry"`
}

// feedFetch is the swappable RSS fetcher (tests replace it).
var feedFetch = fetchRSS

func fetchRSS(channelID string) (title string, videos []channelVideo, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://www.youtube.com/feeds/videos.xml?channel_id="+channelID, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("channel feed fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("channel feed: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", nil, err
	}
	return parseRSS(body)
}

func parseRSS(body []byte) (title string, videos []channelVideo, err error) {
	var f rssFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		return "", nil, fmt.Errorf("parse channel feed: %w", err)
	}
	for _, e := range f.Entries {
		if !validVideoID(e.VideoID) {
			continue
		}
		views, _ := strconv.ParseInt(e.Group.Community.Stats.Views, 10, 64)
		pub := time.Now().Unix()
		if t, err := time.Parse(time.RFC3339, e.Published); err == nil {
			pub = t.Unix()
		}
		thumb := strings.Replace(e.Group.Thumb.URL, "http://", "https://", 1)
		title := e.Title
		if title == "" {
			title = e.VideoID
		}
		videos = append(videos, channelVideo{ID: e.VideoID, Title: title, Thumbnail: thumb, Views: views, Published: pub})
	}
	return f.Title, videos, nil
}

// refreshChannel fetches the RSS feed and replaces the cached video list.
func refreshChannel(store *Store, channelID string) error {
	title, videos, err := feedFetch(channelID)
	if err != nil {
		return err
	}
	if err := store.upsertChannel(channelID, title, time.Now()); err != nil {
		return err
	}
	return store.replaceChannelVideos(channelID, videos, time.Now())
}
