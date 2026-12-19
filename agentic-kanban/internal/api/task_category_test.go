package api

import "testing"

func TestTicketTaskCategory(t *testing.T) {
	cases := []struct {
		labels []string
		want   string
	}{
		{nil, ""},
		{[]string{" Feature ", "bug"}, "feature"},
		{[]string{"custom", "bug"}, "bug"},
		{[]string{"Docs"}, "docs"},
		{[]string{"", "  ", "chore"}, "chore"},
	}
	for _, tc := range cases {
		if got := ticketTaskCategory(tc.labels); got != tc.want {
			t.Errorf("ticketTaskCategory(%v) = %q, want %q", tc.labels, got, tc.want)
		}
	}
}
