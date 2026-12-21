package api_test

import (
	"fmt"
	"testing"

	"github.com/jmelahman/kanban/internal/perffixture"
)

// BenchmarkBoardFilesList times GET /api/boards/{id}/files on a board with
// 300 tickets, warm: after one call has populated any parsed-ticket cache.
// The list endpoint used by kanban files list all day should stay under 50 ms
// warm as Done grows.
func BenchmarkBoardFilesList(b *testing.B) {
	f := perffixture.New(b, perffixture.Size{
		Name: "300", Boards: 1, Tickets: 300, Sessions: 60, Research: 3, ErrorTickets: 5,
	})
	path := fmt.Sprintf("/api/boards/%d/files", f.Boards[0].ID)
	f.Get(b, path)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f.Get(b, path)
	}
}
