package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeJar(t *testing.T, contents string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cookies.txt")
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadCookieJarBasics(t *testing.T) {
	path := writeJar(t, "\ufeff# Netscape HTTP Cookie File\n"+
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc\r\n"+
		"\n"+
		"junk\tTRUE\t/\n"+
		".youtube.com\tFALSE\t/\tFALSE\t1\tSAPISID\texpired\r\n"+
		"example.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tnope\n"+
		"youtube.com.example.org\tTRUE\t/\tTRUE\t1893456000\tSAPISID\tsapEVIL\r\n"+
		"nonyoutube.com\tTRUE\t/\tTRUE\t1893456000\t__Secure-3PAPISID\tsapEVIL2\n"+
		".youtube.com\tTRUE\t/\tTRUE\t0\tPREF\tsession\n", 0o600)

	jar, err := readCookieJar(path)
	if err != nil {
		t.Fatalf("readCookieJar: %v", err)
	}
	if len(jar.Cookies) != 2 {
		t.Fatalf("cookies = %d, want 2 (%+v)", len(jar.Cookies), jar.Cookies)
	}
	for _, c := range jar.Cookies {
		if c.Domain != ".youtube.com" {
			t.Errorf("domain = %q, want .youtube.com", c.Domain)
		}
	}
	if jar.Cookies[0].Name != "LOGIN_INFO" || jar.Cookies[1].Name != "PREF" {
		t.Errorf("names = %q, %q", jar.Cookies[0].Name, jar.Cookies[1].Name)
	}
	// CR from a Windows export must not stick to the value, and the two expiry
	// kinds must stay distinguishable: dated cookie vs session cookie.
	if jar.Cookies[0].Value != "abc" || jar.Cookies[1].Value != "session" {
		t.Errorf("values = %q, %q — want CR stripped", jar.Cookies[0].Value, jar.Cookies[1].Value)
	}
	if jar.Cookies[0].Expires.IsZero() {
		t.Error("LOGIN_INFO keeps a dated expiry, got a zero one")
	}
	if !jar.Cookies[1].Expires.IsZero() {
		t.Errorf("PREF is a session cookie, got Expires %v", jar.Cookies[1].Expires)
	}
	if !jar.Cookies[0].Secure {
		t.Error("the TRUE secure flag was not parsed")
	}
	if jar.Auth.SID != "" {
		t.Errorf("SID = %q, want none: SAPISID expired, lookalike domains dropped", jar.Auth.SID)
	}
	if jar.Auth.Count != 2 {
		t.Errorf("Auth.Count = %d, want 2", jar.Auth.Count)
	}
	if jar.Path != path {
		t.Errorf("Path = %q, want %q", jar.Path, path)
	}
	if fi, err := os.Stat(path); err != nil || !jar.ModTime.Equal(fi.ModTime().UTC()) {
		t.Errorf("ModTime = %v", jar.ModTime)
	}
}

func jarLine(name, value string) string {
	return ".youtube.com\tTRUE\t/\tTRUE\t1893456000\t" + name + "\t" + value + "\n"
}

func TestCookieAuthDetection(t *testing.T) {
	cases := []struct {
		name    string
		lines   string
		want    bool
		wantSID string
	}{
		{"login info and sapisid", jarLine("LOGIN_INFO", "abc") + jarLine("SAPISID", "x"), true, "x"},
		{"3p apisid", jarLine("LOGIN_INFO", "abc") + jarLine("__Secure-3PAPISID", "z"), true, "z"},
		{"1p apisid", jarLine("LOGIN_INFO", "abc") + jarLine("__Secure-1PAPISID", "w"), true, "w"},
		{"sapisid preferred over 3p", jarLine("LOGIN_INFO", "abc") + jarLine("__Secure-3PAPISID", "z") + jarLine("SAPISID", "x"), true, "x"},
		{"sapisid without login info", jarLine("SAPISID", "x") + jarLine("PREF", "f"), false, "x"},
		{"neither", jarLine("PREF", "f") + jarLine("VISITOR_INFO1_LIVE", "v"), false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeJar(t, "# Netscape HTTP Cookie File\n"+tc.lines, 0o600)
			jar, err := readCookieJar(path)
			if err != nil {
				t.Fatal(err)
			}
			if jar.Auth.LoggedIn != tc.want {
				t.Errorf("LoggedIn = %v, want %v", jar.Auth.LoggedIn, tc.want)
			}
			if jar.Auth.SID != tc.wantSID {
				t.Errorf("SID = %q, want %q", jar.Auth.SID, tc.wantSID)
			}
			if jar.Auth.Count != len(jar.Cookies) {
				t.Errorf("Count = %d, want %d", jar.Auth.Count, len(jar.Cookies))
			}
		})
	}
}

func TestCookieJarDomainAndScope(t *testing.T) {
	path := writeJar(t, "www.youtube.com\tTRUE\t/\tTRUE\t1893456000\tSAPISID\tsapHOST\n"+
		".youtube.com\tTRUE\t/\tTRUE\t1893456000\tSAPISID\tsapWIDE\n"+
		"music.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\thostonly\n", 0o600)
	jar, err := readCookieJar(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(jar.Cookies) != 3 {
		t.Fatalf("cookies = %d, want 3", len(jar.Cookies))
	}
	if jar.Auth.SID != "sapWIDE" {
		t.Errorf("SID = %q, want the .youtube.com-scoped value", jar.Auth.SID)
	}

	narrow := writeJar(t, "music.youtube.com\tTRUE\t/\tTRUE\t1893456000\tSAPISID\tonlyHost\n"+
		"music.youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc\n", 0o600)
	jar, err = readCookieJar(narrow)
	if err != nil {
		t.Fatal(err)
	}
	if jar.Auth.SID != "onlyHost" || !jar.Auth.LoggedIn {
		t.Errorf("auth = %+v, want a host-scoped jar still usable", jar.Auth)
	}
}

func TestCookieJarPermissions(t *testing.T) {
	line := ".youtube.com\tTRUE\t/\tTRUE\t1893456000\tLOGIN_INFO\tabc\n"
	for _, tc := range []struct {
		mode os.FileMode
		want bool
	}{{0o600, false}, {0o644, true}, {0o677, true}} {
		t.Run(fmt.Sprintf("%04o", tc.mode), func(t *testing.T) {
			path := writeJar(t, line, tc.mode)
			jar, err := readCookieJar(path)
			if err != nil {
				t.Fatal(err)
			}
			if jar.WorldReadable != tc.want {
				t.Errorf("WorldReadable = %v, want %v", jar.WorldReadable, tc.want)
			}
		})
	}
}

func TestCookieJarMissingFile(t *testing.T) {
	_, err := readCookieJar(filepath.Join(t.TempDir(), "nope.txt"))
	if !os.IsNotExist(err) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}
