package main

import "regexp"

var (
	// YouTube video IDs are exactly 11 chars of [A-Za-z0-9_-]; anything else is rejected before exec.
	videoIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	formatIDRe = regexp.MustCompile(`^[0-9]{1,6}$`)
)

func validVideoID(s string) bool  { return videoIDRe.MatchString(s) }
func validFormatID(s string) bool { return formatIDRe.MatchString(s) }
