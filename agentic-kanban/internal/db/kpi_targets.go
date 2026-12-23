package db

import "context"

// KPITargets returns the targets the user set for the Insights KPIs, by KPI
// id. Like the worker caps they live here so no checkout can change them.
func (s *Store) KPITargets(ctx context.Context) (map[string]float64, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT kpi,target FROM kpi_targets")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var id string
		var target float64
		if err := rows.Scan(&id, &target); err != nil {
			return nil, err
		}
		out[id] = target
	}
	return out, rows.Err()
}

// ChangeKPITargets sets the targets named in changes and removes those that
// are nil. Others stay as they are.
func (s *Store) ChangeKPITargets(ctx context.Context, changes map[string]*float64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, target := range changes {
		if target == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM kpi_targets WHERE kpi=?", id)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO kpi_targets(kpi,target) VALUES(?,?)
				ON CONFLICT(kpi) DO UPDATE SET target=excluded.target`, id, *target)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
