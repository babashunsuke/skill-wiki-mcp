package version

import "testing"

func TestStringUsesLinkTimeValue(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "v1.2.3-4-gabcdef0"
	if got := String(); got != "1.2.3-4-gabcdef0" {
		t.Fatalf("got %q", got)
	}
	version = ""
	if String() == "" {
		t.Fatal("must never be empty")
	}
}
