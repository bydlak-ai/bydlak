package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/bydlak-ai/bydlak/internal/core"
	"github.com/bydlak-ai/bydlak/internal/outbox"
	"github.com/bydlak-ai/bydlak/internal/plan"
)

// Approval requests must reach the original conversation or fail closed. Unlike
// general notifications, neither a broadcast nor a partial owner chain is safe.
func approvalChat(ctx context.Context, tx *sql.Tx, id string) (string, string, error) {
	for i := 0; i < ownerChainMax && !outbox.IsBroadcast(id); i++ {
		var owner, principal string
		if err := tx.QueryRowContext(ctx, "SELECT owner, principal FROM sessions WHERE id=?", id).Scan(&owner, &principal); err != nil {
			return "", "", err
		}
		if owner == "" {
			if principal == "" {
				principal = core.PrincipalLocal
			}
			return id, principal, nil
		}
		id = owner
	}
	return "", "", fmt.Errorf("no originating conversation for approval")
}

func (s *Store) RequestPlanApproval(ctx context.Context, n plan.Node, session, outcome, question string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	chat, principal, err := approvalChat(ctx, tx, n.Origin)
	if err != nil {
		return err
	}
	caller, p, err := approvalChat(ctx, tx, session)
	if err != nil {
		return err
	}
	if chat != caller || principal != p {
		return fmt.Errorf("approval must come from the originating conversation")
	}
	now := time.Now().UnixNano()
	res, err := tx.ExecContext(ctx, `UPDATE plan_nodes SET status='blocked', outcome=?, updated_at=? WHERE id=? AND status=? AND origin=? AND owner=?`, outcome+"\nApproval: "+question, now, n.ID, n.Status, n.Origin, n.Owner)
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil || rows != 1 {
		return fmt.Errorf("approval: node #%d changed; reread it", n.ID)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO outbox(message,session_id,principal,source,created_at) VALUES(?,?,?,?,?)`, fmt.Sprintf("Approval needed for #%d: %s\n%s\nReply here to approve or decline.", n.ID, question, outcome), chat, principal, fmt.Sprintf("approval:%d", n.ID), now)
	if err != nil {
		return err
	}
	return tx.Commit()
}
