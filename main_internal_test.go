package main

import "testing"

func TestIsReleaseTag(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"v0.11.2":                               true,
		"v0.11.2+dirty":                         false,
		"v0.11.3-0.20261228134736-1c4432f2fd9d": false,
		"v0.11.3-0.20261228134736-1c4432f2fd9d+dirty": false,
		"(devel)": false,
		"":        false,
	}

	for tag, want := range tests {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()

			if got := isReleaseTag(tag); got != want {
				t.Errorf("got %t, want %t", got, want)
			}
		})
	}
}
