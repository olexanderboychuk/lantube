package main

import "regexp"

// YouTube video IDs are exactly 11 chars of [A-Za-z0-9_-]; anything else is rejected before exec.
var videoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

func validVideoID(s string) bool { return videoIDRe.MatchString(s) }
