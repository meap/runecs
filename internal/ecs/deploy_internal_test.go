package ecs

import "testing"

func TestReplaceImageTag(t *testing.T) {
	t.Parallel()

	const (
		retaggedImage                 = "web:v2"
		retaggedImageWithRegistryPort = "registry:5000/web:v2"
	)

	tests := []struct {
		name  string
		image string
		want  string
	}{
		{"without tag", "web", retaggedImage},
		{"with tag", "web:v1", retaggedImage},
		{"registry port without tag", "registry:5000/web", retaggedImageWithRegistryPort},
		{"registry port with tag", "registry:5000/web:v1", retaggedImageWithRegistryPort},
		{"digest", "web@sha256:abc", retaggedImage},
		{"registry port with tag and digest", "registry:5000/web:v1@sha256:abc", retaggedImageWithRegistryPort},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := replaceImageTag(tt.image, "v2"); got != tt.want {
				t.Errorf("replaceImageTag(%q) = %q, want %q", tt.image, got, tt.want)
			}
		})
	}
}
