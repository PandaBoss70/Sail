package main

import (
	"testing"
	"time"
)

func TestLearnedHostLimit(t *testing.T) {
	now := time.Now()
	learnHostLimit("Files.Example.com.", 4, now)
	if learnedHostLimit("files.example.com", now) != 4 {
		t.Fatal("not learned")
	}
	learnHostLimit("files.example.com", 8, now)
	if learnedHostLimit("files.example.com", now) != 4 {
		t.Fatal("a learned limit must not be raised by a later guess")
	}
	if learnedHostLimit("files.example.com", now.Add(learnedHostLimitTTL+time.Second)) != 0 {
		t.Fatal("limit must expire")
	}
	learnHostLimit("one.example.com", 0, now)
	if learnedHostLimit("one.example.com", now) != 1 {
		t.Fatal("floor is one connection")
	}
}
