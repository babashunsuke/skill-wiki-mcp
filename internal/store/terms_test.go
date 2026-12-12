package store

import (
	"strings"
	"testing"
)

func TestExtractTerms(t *testing.T) {
	cases := map[string][]string{
		"how do I build a GStreamer pipeline?": {"build", "gstreamer", "pipeline"},
		"映像処理のビルド手順を知りたい":                      {"映像処理", "映像", "像処", "処理", "ビルド", "手順", "知"},
		"Yoctoでカメラ":                            {"yocto", "カメラ"},
	}
	for q, want := range cases {
		var got []string
		for _, tm := range ExtractTerms(q) {
			got = append(got, tm.Text)
		}
		// Single-rune terms are dropped.
		var filtered []string
		for _, w := range want {
			if len([]rune(w)) >= 2 {
				filtered = append(filtered, w)
			}
		}
		if strings.Join(got, "|") != strings.Join(filtered, "|") {
			t.Errorf("ExtractTerms(%q) = %v, want %v", q, got, filtered)
		}
	}
}
