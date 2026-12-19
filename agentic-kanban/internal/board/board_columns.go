package board

import "strings"

// ColumnSortNewestFirst is the supported ColumnSort mode: a column shown
// newest-moved-first, derived from ticket history.
const ColumnSortNewestFirst = "newest-first"

// NewestFirst reports whether column is configured newest-first in
// ColumnSort.
func (b *Board) NewestFirst(column string) bool {
	return b != nil && b.ColumnSort[column] == ColumnSortNewestFirst
}

// AutoColumnsEnabled reports whether tickets move between columns on their
// own as their workers run (see Board.AutoColumns). A nil board is on.
func (b *Board) AutoColumnsEnabled() bool {
	return b == nil || b.AutoColumns == nil || *b.AutoColumns
}

// ColumnUntriaged is the review column agents file tickets into by default.
const ColumnUntriaged = "Untriaged"

// IsUntriaged reports whether column is the Untriaged review column.
func IsUntriaged(column string) bool {
	return strings.EqualFold(strings.TrimSpace(column), ColumnUntriaged)
}

// DefaultColumn is the column a ticket created by actor lands in when no
// column is named. With an Untriaged column, agent actors file there and the
// user's tickets keep the default first non-Untriaged column (Backlog when
// Untriaged is placed before it). Without Untriaged, every actor uses the
// first column.
func (b *Board) DefaultColumn(actor string) string {
	if b == nil || len(b.Columns) == 0 {
		return ""
	}
	firstDefault := ""
	for _, c := range b.Columns {
		if !IsUntriaged(c) {
			firstDefault = c
			break
		}
	}
	if firstDefault == "" {
		firstDefault = b.Columns[0]
	}
	if b.IsAgentActorOn(actor) {
		for _, c := range b.Columns {
			if IsUntriaged(c) {
				return c
			}
		}
	}
	return firstDefault
}
