package api

import (
	"slices"
	"testing"
)

func TestDisambiguateLabels(t *testing.T) {
	tests := []struct {
		name   string
		labels []string
		paths  []string
		want   []string
	}{
		{
			name:   "unique names stay unchanged",
			labels: []string{"api", "web"},
			paths:  []string{"/home/me/work/api", "/home/me/tools/web"},
			want:   []string{"api", "web"},
		},
		{
			name:   "two clashes add one parent folder",
			labels: []string{"api", "api"},
			paths:  []string{"/home/me/work/api", "/home/me/home/api"},
			want:   []string{"work/api", "home/api"},
		},
		{
			name:   "three clashes all stay distinct",
			labels: []string{"api", "api", "api"},
			paths:  []string{"/x/one/api", "/x/two/api", "/x/three/api"},
			want:   []string{"one/api", "two/api", "three/api"},
		},
		{
			name:   "clashes that differ only two folders up",
			labels: []string{"api", "api"},
			paths:  []string{"/x/work/repo/api", "/y/home/repo/api"},
			want:   []string{"work/repo/api", "home/repo/api"},
		},
		{
			name:   "project_dir label covers its path suffix",
			labels: []string{"services/api", "services/api"},
			paths:  []string{"/srv/work/repo/services/api", "/srv/home/repo/services/api"},
			want:   []string{"work/repo/services/api", "home/repo/services/api"},
		},
		{
			name:   "only the remaining clash keeps growing",
			labels: []string{"api", "api", "api"},
			paths:  []string{"/x/a/api", "/y/a/api", "/z/b/api"},
			want:   []string{"x/a/api", "y/a/api", "b/api"},
		},
		{
			name:   "label unrelated to path prepends the path before it",
			labels: []string{"my api", "my api"},
			paths:  []string{"/x/work/repo", "/y/home/repo"},
			want:   []string{"work/repo/my api", "home/repo/my api"},
		},
		{
			name:   "identical paths stop at the root",
			labels: []string{"api", "api"},
			paths:  []string{"/x/work/api", "/x/work/api"},
			want:   []string{"x/work/api", "x/work/api"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := disambiguateLabels(tc.labels, tc.paths)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("disambiguateLabels(%v, %v) = %v, want %v", tc.labels, tc.paths, got, tc.want)
			}
		})
	}
}
