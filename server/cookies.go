package main

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// ytAuth is what a cookie jar says about the YouTube login behind it.
type ytAuth struct {
	LoggedIn bool
	SID      string
	Count    int
}

// cookieJar is a Netscape cookie file read for InnerTube requests. Values stay
// in memory: nothing here formats a cookie into a string that could be logged.
type cookieJar struct {
	Path          string
	ModTime       time.Time
	Cookies       []*http.Cookie
	Auth          ytAuth
	WorldReadable bool
}

// readCookieJar parses path. os.ErrNotExist is returned unwrapped so callers can
// tell "no export yet" from a broken file. Comments, blank lines, CR and a UTF-8
// BOM are tolerated; malformed lines and non-YouTube domains are dropped.
func readCookieJar(path string) (*cookieJar, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	jar := &cookieJar{
		Path:          path,
		ModTime:       fi.ModTime().UTC(),
		Cookies:       []*http.Cookie{},
		WorldReadable: fi.Mode().Perm()&0o077 != 0,
	}

	now := time.Now().Unix()
	lines := strings.Split(strings.TrimPrefix(string(raw), "\ufeff"), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if !strings.HasPrefix(line, "#HttpOnly_") {
				continue
			}
			line = strings.TrimPrefix(line, "#HttpOnly_")
		}
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			continue
		}
		domain, pathOK, secure, expires, name, value := f[0], f[2], f[3], f[4], f[5], f[6]
		if name == "" || value == "" || !ytDomain(domain) {
			continue
		}
		// An expiry that is not an integer drops the whole line; a float-formatted
		// export would show up as a smaller Auth.Count, not as an error.
		exp, err := strconv.ParseInt(expires, 10, 64)
		if err != nil {
			continue
		}
		if exp > 0 && exp < now {
			continue
		}
		ck := &http.Cookie{Name: name, Value: value, Domain: domain, Path: pathOK, Secure: secure == "TRUE"}
		if exp > 0 {
			ck.Expires = time.Unix(exp, 0)
		}
		jar.Cookies = append(jar.Cookies, ck)
	}

	jar.Auth.Count = len(jar.Cookies)
	// Logged in means LOGIN_INFO plus one of the InnerTube API SIDs. SAPISID is
	// the one the WEB client signs SAPISIDHASH with.
	var loginInfo bool
	for _, c := range jar.Cookies {
		if c.Name == "LOGIN_INFO" {
			loginInfo = true
			break
		}
	}
	for _, name := range []string{"SAPISID", "__Secure-3PAPISID", "__Secure-1PAPISID"} {
		if v := sidValue(jar.Cookies, name); v != "" {
			jar.Auth.SID = v
			break
		}
	}
	jar.Auth.LoggedIn = loginInfo && jar.Auth.SID != ""
	return jar, nil
}

// ytDomain accepts youtube.com and its subdomains only. A lookalike domain in the
// file must not have its cookies attached to a YouTube request, nor be used to sign.
func ytDomain(domain string) bool {
	return domain == "youtube.com" || strings.HasSuffix(domain, ".youtube.com")
}

// sidValue prefers the cookie scoped to .youtube.com, so a host-scoped duplicate
// cannot shadow the one every YouTube host sends.
func sidValue(cookies []*http.Cookie, name string) string {
	for _, wide := range []bool{false, true} {
		for _, c := range cookies {
			if c.Name == name && (wide || c.Domain == ".youtube.com") {
				return c.Value
			}
		}
	}
	return ""
}
