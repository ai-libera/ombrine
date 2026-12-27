package main

import (
	"flag"
	"testing"
)

func TestWebDriverOptIn(t *testing.T) {
	f := flag.Lookup("webdriver")
	if f == nil || f.DefValue != "false" {
		t.Fatal("expected an explicit, default-off -webdriver switch")
	}
}
