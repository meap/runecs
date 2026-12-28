package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const publishedTag = "v0.11.2"

func TestNewerVersion(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		currentVersion string
		latestTag      string
		want           string
	}{
		"newer release":            {currentVersion: "0.11.1", latestTag: publishedTag, want: "0.11.2"},
		"numeric comparison":       {currentVersion: "0.9.0", latestTag: "v0.10.0", want: "0.10.0"},
		"same release":             {currentVersion: "0.11.2", latestTag: publishedTag, want: ""},
		"older release":            {currentVersion: "0.12.0", latestTag: publishedTag, want: ""},
		"snapshot of next release": {currentVersion: "0.11.3-next", latestTag: publishedTag, want: ""},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.RedirectHandler("/meap/runecs/releases/tag/"+test.latestTag, http.StatusFound))
			defer server.Close()

			got, err := newerVersionAt(t.Context(), server.URL, test.currentVersion)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestNewerVersionSkipsRequestForDevelopmentBuilds(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected request")
	}))
	defer server.Close()

	for _, currentVersion := range []string{"dev", "No version provided"} {
		got, err := newerVersionAt(t.Context(), server.URL, currentVersion)
		if got != "" || err != nil {
			t.Errorf("%s: got %q, %v", currentVersion, got, err)
		}
	}
}

func TestNewerVersionFailsOnUnusableResponse(t *testing.T) {
	t.Parallel()

	handlers := map[string]http.Handler{
		"server error": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}),
		"redirect without version": http.RedirectHandler("/meap/runecs/releases", http.StatusFound),
	}

	for name, handler := range handlers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(handler)
			defer server.Close()

			got, err := newerVersionAt(t.Context(), server.URL, "0.11.1")
			if got != "" || err == nil {
				t.Errorf("got %q, %v, want an error", got, err)
			}
		})
	}
}
