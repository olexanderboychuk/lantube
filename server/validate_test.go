package main

import "testing"

func TestValidVideoID(t *testing.T) {
	good := []string{"dQw4w9WgXcQ", "abcdefghijk", "ABCDEFGHIJK", "01234567890", "-_abc_-1234", "___________", "4_8iF5Z0j2K", "S73Nzksy6rU"}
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
