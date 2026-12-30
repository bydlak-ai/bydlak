package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/bydlak-ai/bydlak/internal/plan"
)

func (s *Store) migrateMissions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS missions (
 root INTEGER PRIMARY KEY AUTOINCREMENT, workspace TEXT NOT NULL, owner TEXT NOT NULL REFERENCES sessions(id),
 generation INTEGER NOT NULL, revision INTEGER NOT NULL, body BLOB NOT NULL, UNIQUE(workspace, owner));
 CREATE TABLE IF NOT EXISTS mission_revisions (
 root INTEGER NOT NULL REFERENCES missions(root), revision INTEGER NOT NULL,
 contract BLOB NOT NULL, PRIMARY KEY(root, revision));
 CREATE TABLE IF NOT EXISTS mission_conventions (
 workspace TEXT PRIMARY KEY, body BLOB NOT NULL);`)
	return err
}

func (s *Store) CreateMission(ctx context.Context, workspace, owner string, contract plan.MissionContract) (plan.Mission, error) {
	if err := contract.Validate(); err != nil {
		return plan.Mission{}, err
	}
	if workspace == "" || owner == "" {
		return plan.Mission{}, fmt.Errorf("mission requires a workspace and owner chat")
	}
	if contract.Conventions == nil {
		var raw []byte
		err := s.db.QueryRowContext(ctx, `SELECT body FROM mission_conventions WHERE workspace=?`, workspace).Scan(&raw)
		if err == nil {
			if err := json.Unmarshal(raw, &contract.Conventions); err != nil {
				return plan.Mission{}, err
			}
		} else if err != sql.ErrNoRows {
			return plan.Mission{}, err
		}
	}
	m := plan.Mission{Workspace: workspace, Owner: owner, Generation: 1, Contract: contract, Snapshot: plan.MissionSnapshot{Accepted: true, Revision: 1}}
	body, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO missions (workspace,owner,generation,revision,body) SELECT ?,?,1,1,? FROM sessions WHERE id=? AND owner='' AND parent_id='' AND (origin='' OR origin='user')`, workspace, owner, body, owner)
	if err != nil {
		return m, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return m, fmt.Errorf("mission owner must be an existing operator chat")
	}
	id, err := res.LastInsertId()
	if err != nil {
		return m, err
	}
	m.Root = plan.NodeID(id)
	if err := insertMissionRevision(ctx, tx, m); err != nil {
		return m, err
	}
	return m, tx.Commit()
}

func insertMissionRevision(ctx context.Context, tx *sql.Tx, m plan.Mission) error {
	raw, err := json.Marshal(m.Contract)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO mission_revisions(root,revision,contract) VALUES(?,?,?)`, m.Root, m.Snapshot.Revision, raw); err != nil {
		return err
	}
	if m.Contract.Conventions == nil {
		return nil
	}
	raw, err = json.Marshal(m.Contract.Conventions)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO mission_conventions(workspace,body) VALUES(?,?) ON CONFLICT(workspace) DO UPDATE SET body=excluded.body`, m.Workspace, raw)
	return err
}

func (s *Store) Mission(ctx context.Context, workspace, owner string) (plan.Mission, error) {
	return readMission(s.db.QueryRowContext(ctx, `SELECT root, body FROM missions WHERE workspace=? AND owner=?`, workspace, owner))
}

func readMission(row interface{ Scan(...any) error }) (plan.Mission, error) {
	var id plan.NodeID
	var raw []byte
	if err := row.Scan(&id, &raw); err != nil {
		return plan.Mission{}, err
	}
	var m plan.Mission
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	m.Root = id
	return m, nil
}

func (s *Store) Missions(ctx context.Context, workspace string) ([]plan.Mission, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT root,body FROM missions WHERE workspace=? ORDER BY root`, workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []plan.Mission
	for rows.Next() {
		m, err := readMission(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SaveMission(ctx context.Context, m plan.Mission, previousRevision uint64) (plan.Mission, error) {
	if m.Snapshot.Revision != previousRevision && m.Snapshot.Revision != previousRevision+1 {
		return m, plan.ErrMissionConflict
	}
	expected := m.Generation
	m.Generation++
	raw, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE missions SET generation=?,revision=?,body=? WHERE root=? AND workspace=? AND owner=? AND generation=? AND revision=?`, m.Generation, m.Snapshot.Revision, raw, m.Root, m.Workspace, m.Owner, expected, previousRevision)
	if err != nil {
		return m, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return m, err
	}
	if n != 1 {
		return m, plan.ErrMissionConflict
	}
	if m.Snapshot.Revision != previousRevision {
		if err := insertMissionRevision(ctx, tx, m); err != nil {
			return m, err
		}
	}
	return m, tx.Commit()
}
