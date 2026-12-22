package main

import "testing"

func TestValidVideoID(t *testing.T) {
	good := []string{"dQw4w9WgXcQ", "abcdefghijk", "ABCDEFGHIJK", "01234567890", "-_abc_-1234", "___________", "4_8iF5Z0j2K"}
	bad := []string{
		"", "dQw4w9WgXc", "dQw4w9WgXcQ1", "123456789012",
		"abc def", "abc;rm -rf /tmp", "$(reboot)", "../etc/passwd",
		"dQw4w9WgXcQ/", "dQw4w9WgXcQ\n", "dQw4w9WgXcQ\nmore", "a\tbcdefghij",
		"日本語ビデオID", "UC01234567890123456789ab", "dQw4w9WgX Q",
	}
	for _, s := range good {
		if !validVideoID(s) {
			t.Errorf("validVideoID(%q) = false, want true", s)
		}
	}
	for _, s := range bad {
		if validVideoID(s) {
			t.Errorf("validVideoID(%q) = true, want false", s)
		}
	}
}

func TestValidFormatID(t *testing.T) {
	good := []string{"18", "22", "137", "251", "0"}
	bad := []string{"", "ab", "18;rm", "18 && wget", "1234567", "1 8", "-18", "18\n"}
	for _, s := range good {
		if !validFormatID(s) {
			t.Errorf("validFormatID(%q) = false, want true", s)
		}
	}
	for _, s := range bad {
		if validFormatID(s) {
			t.Errorf("validFormatID(%q) = true, want false", s)
		}
	}
}
