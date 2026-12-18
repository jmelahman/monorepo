package db

import (
	"context"
	"slices"
	"testing"
)

func TestLabelsEncodeDecodeRoundTrip(t *testing.T) {
	cases := [][]string{
		nil,
		{"bug"},
		{"bug", "performance"},
		{`with "quotes"`, `back\slash`, "line\nbreak", "tab\there", "unicode-é-😀", "comma,label"},
	}
	for _, want := range cases {
		encoded := encodeLabels(want)
		got, err := parseLabels(encoded)
		if err != nil {
			t.Fatalf("parseLabels(%q): %v", encoded, err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("labels roundtrip = %#v, want %#v (encoded %q)", got, want, encoded)
		}
	}
	if got, err := parseLabels("[]"); err != nil || got != nil {
		t.Fatalf("parseLabels([]) = %#v, %v; want nil", got, err)
	}
	if got, err := parseLabels(` ["a", "b"] `); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("parseLabels spaced = %#v, %v", got, err)
	}
}
func TestRecurringErrorUpdatePreservesLabelsAndReporter(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b := &Board{Name: "Errors", Slug: "errors", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v, %d", err, len(cols))
	}
	tk := &Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Boom", Slug: "boom", Body: "first", Labels: []string{"bug", "performance"}, Reporter: "director", Fingerprint: "fp1"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	got, err := store.FindOpenTicketByFingerprint(ctx, b.ID, "fp1")
	if err != nil {
		t.Fatalf("FindOpenTicketByFingerprint: %v", err)
	}
	if !slices.Equal(got.Labels, []string{"bug", "performance"}) || got.Reporter != "director" {
		t.Fatalf("found ticket labels=%v reporter=%q, want bug/performance and director", got.Labels, got.Reporter)
	}
	got.Title = "Boom again"
	got.Body = "second"
	if err := store.UpdateTicket(ctx, got); err != nil {
		t.Fatalf("UpdateTicket: %v", err)
	}
	after, err := store.GetTicket(ctx, tk.ID)
	if err != nil {
		t.Fatalf("GetTicket: %v", err)
	}
	if !slices.Equal(after.Labels, []string{"bug", "performance"}) || after.Reporter != "director" {
		t.Fatalf("after recurrence labels=%v reporter=%q, want bug/performance and director", after.Labels, after.Reporter)
	}
}
