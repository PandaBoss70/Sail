package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A video section is a start and an optional end, as clock times ("1:23", "01:02:03" or plain seconds).

func parseClockSeconds(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
	}
	parts := strings.Split(s, ":")
	if len(parts) > 3 {
		return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
	}
	total := 0
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || len(p) > 5 {
			return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
		}
		n, e := strconv.Atoi(p)
		if e != nil || n < 0 {
			return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
		}
		if i > 0 && n > 59 {
			return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
		}
		total = total*60 + n
	}
	if total > 24*3600*7 {
		return 0, errors.New("Enter a time such as 1:23 or 0:01:23")
	}
	return total, nil
}

func clockText(sec int) string {
	return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec%3600/60, sec%60)
}

// normalizeSection checks a start and end and returns them as H:MM:SS (end empty means until the end).
func normalizeSection(start, end string) (string, string, error) {
	start, end = strings.TrimSpace(start), strings.TrimSpace(end)
	if start == "" && end == "" {
		return "", "", nil
	}
	s := 0
	if start != "" {
		v, e := parseClockSeconds(start)
		if e != nil {
			return "", "", e
		}
		s = v
	}
	if end == "" {
		return clockText(s), "", nil
	}
	v, e := parseClockSeconds(end)
	if e != nil {
		return "", "", e
	}
	if v <= s {
		return "", "", errors.New("The end time must be after the start time")
	}
	return clockText(s), clockText(v), nil
}

// sectionArg is yt-dlp's --download-sections value for a normalized start and end.
func sectionArg(start, end string) string {
	if start == "" && end == "" {
		return ""
	}
	if start == "" {
		start = "0:00:00"
	}
	if end == "" {
		end = "inf"
	}
	return "*" + start + "-" + end
}

// sectionSuffix keeps a part apart from the whole video in the file name.
func sectionSuffix(start, end string) string {
	if start == "" && end == "" {
		return ""
	}
	f := func(s string) string { return strings.ReplaceAll(s, ":", ".") }
	if start == "" {
		start = "0:00:00"
	}
	if end == "" {
		return " (from " + f(start) + ")"
	}
	return " (" + f(start) + " to " + f(end) + ")"
}
