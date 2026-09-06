package plan

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

const MissionCreateFileVerifier = "create-file-sha256"
const MissionDraftVerifier = "draft-file-receipt"

type MissionDrafter func(context.Context, Mission, MissionCriterion) (string, error)

type MissionStore interface {
	Missions(context.Context, string) ([]Mission, error)
	SaveMission(context.Context, Mission, uint64) (Mission, error)
}

func MissionFileSubject(f MissionFileCreate) string {
	return fmt.Sprintf("%s:%x", f.Path, sha256.Sum256([]byte(f.Content)))
}

func validateMissionFile(c MissionCriterion) error {
	f := c.Create
	if f == nil {
		return nil
	}
	p := f.Path
	if !fs.ValidPath(p) || p == "." || strings.ContainsAny(p, "\\\x00") || len(f.Content) > 1<<20 {
		return fmt.Errorf("invalid mission file path or content size")
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Errorf("mission cannot write hidden paths")
		}
	}
	if f.Draft != "" {
		if f.Content != "" || len(f.Draft) > 16000 || c.Verifier != MissionDraftVerifier || c.Subject != f.Path {
			return fmt.Errorf("draft must name its exact destination and contain no predetermined content")
		}
		return nil
	}
	if c.Verifier != MissionCreateFileVerifier || c.Subject != MissionFileSubject(*f) {
		return fmt.Errorf("file operation does not match criterion verifier and subject")
	}
	return nil
}

// StepMission persists intent before issuing a narrowly scoped, exclusive file create.
func StepMission(ctx context.Context, store MissionStore, m Mission, now time.Time, draft MissionDrafter) error {
	d := m.Decision(now)
	rev := m.Snapshot.Revision
	if m.Snapshot.Stopped {
		if m.Snapshot.Work == nil || m.Snapshot.Work.State != MissionWorkQueued {
			return nil
		}
		m.Snapshot.Work = nil
		_, err := store.SaveMission(ctx, m, rev)
		return err
	}
	var criterion MissionCriterion
	for _, c := range m.Contract.Criteria {
		if c.ID == d.Criterion {
			criterion = c
			break
		}
	}
	switch {
	case d.Action == MissionDispatch:
		if criterion.Create == nil && criterion.Publish == nil {
			if m.Failures == nil {
				m.Failures = map[string]string{}
			}
			m.Failures[criterion.ID] = "no supported executor; provide a scoped operation or record a blocker"
		} else {
			m.Snapshot.Work = &MissionWork{ID: fmt.Sprintf("mission:%d:%d", m.Root, m.Generation+1), Criterion: criterion.ID, State: MissionWorkQueued}
		}
		_, err := store.SaveMission(ctx, m, rev)
		return err
	case m.Snapshot.Work == nil:
		return nil
	case m.Snapshot.Work.State == MissionWorkQueued:
		if !now.Before(m.Contract.Deadline) {
			m.Snapshot.Work = nil
			_, err := store.SaveMission(ctx, m, rev)
			return err
		}
		if err := validateMissionRef(criterion); err != nil {
			return err
		}
		if err := validateMissionFile(criterion); err != nil {
			return err
		}
		if criterion.Create == nil && criterion.Publish == nil {
			return fmt.Errorf("queued mission operation missing")
		}
		if criterion.Create != nil && criterion.Create.Draft != "" && m.Snapshot.Work.Drafted == nil {
			return draftMissionFile(ctx, store, m, criterion, draft)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		m.Snapshot.Work.State = MissionWorkUnresolved
		if m.Attempts == nil {
			m.Attempts = map[string]int{}
		}
		m.Attempts[criterion.ID]++
		var err error
		m, err = store.SaveMission(ctx, m, rev)
		if err != nil {
			return err
		}
		// The host serializes operator mutations with this handoff. A failed or
		// interrupted operation remains recoverable from the durable intent.
		return finishMissionFile(ctx, store, m, criterion, true)
	case d.Action == MissionInspect:
		return finishMissionFile(ctx, store, m, criterion, false)
	default:
		return nil
	}
}

func finishMissionFile(ctx context.Context, store MissionStore, m Mission, c MissionCriterion, issue bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateMissionFile(c); err != nil {
		return err
	}
	var ok bool
	var detail, receipt string
	if c.Publish != nil {
		if err := validateMissionRef(c); err != nil {
			return err
		}
		refCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		ok, detail = observeMissionRef(refCtx, *c.Publish, issue)
		receipt = MissionRefSubject(*c.Publish)
	} else {
		f := c.Create
		if f == nil {
			return fmt.Errorf("mission receipt has no operation")
		}
		if f.Draft != "" {
			f = m.Snapshot.Work.Drafted
			if f == nil || f.Path != c.Create.Path || f.Draft != "" {
				return fmt.Errorf("draft has no matching durable receipt")
			}
		}
		ok, detail = observeMissionFile(m.Workspace, *f, issue)
		receipt = MissionFileSubject(*f)
	}
	m.Snapshot.Work = nil
	if ok {
		m.Snapshot.Evidence = append(m.Snapshot.Evidence, MissionEvidence{Criterion: c.ID, Verifier: c.Verifier, Subject: c.Subject, Revision: m.Snapshot.Revision, Passed: true, Receipt: receipt})
	} else {
		if m.Failures == nil {
			m.Failures = map[string]string{}
		}
		m.Failures[c.ID] = detail
	}
	_, err := store.SaveMission(ctx, m, m.Snapshot.Revision)
	return err
}

func draftMissionFile(ctx context.Context, store MissionStore, m Mission, c MissionCriterion, draft MissionDrafter) error {
	rev := m.Snapshot.Revision
	if draft == nil || m.Calls >= m.Contract.MaxCalls {
		if m.Failures == nil {
			m.Failures = map[string]string{}
		}
		m.Failures[c.ID] = "no bounded model worker available or model call budget exhausted"
		m.Snapshot.Work = nil
		_, err := store.SaveMission(ctx, m, rev)
		return err
	}
	m.Calls++
	m, err := store.SaveMission(ctx, m, rev)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithDeadline(ctx, m.Contract.Deadline)
	defer cancel()
	text, err := draft(callCtx, m, c)
	if err != nil || strings.TrimSpace(text) == "" || len(text) > 16000 {
		if m.Failures == nil {
			m.Failures = map[string]string{}
		}
		m.Failures[c.ID] = "model did not produce a usable draft; review the request before retrying"
		m.Snapshot.Work = nil
	} else {
		m.Snapshot.Work.Drafted = &MissionFileCreate{Path: c.Create.Path, Content: text}
	}
	_, err = store.SaveMission(ctx, m, rev)
	return err
}

func observeMissionFile(workspace string, f MissionFileCreate, issue bool) (bool, string) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return false, "workspace unavailable"
	}
	defer func() { _ = root.Close() }()
	// Refuse to traverse symlinks, including symlinks resolving inside the workspace.
	parts := strings.Split(f.Path, "/")
	for i := range parts {
		name := strings.Join(parts[:i+1], "/")
		info, e := root.Lstat(name)
		if errors.Is(e, fs.ErrNotExist) && i == len(parts)-1 {
			break
		}
		if e != nil || info.Mode()&fs.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return false, "unsafe or unavailable target path"
		}
	}
	if issue {
		file, e := root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if e == nil {
			_, writeErr := io.WriteString(file, f.Content)
			syncErr := file.Sync()
			closeErr := file.Close()
			if errors.Join(writeErr, syncErr, closeErr) != nil {
				return false, "file create did not finish; inspect the target"
			}
			dir, err := root.Open(path.Dir(f.Path))
			if err != nil {
				return false, "could not open target directory for durability"
			}
			err = errors.Join(dir.Sync(), dir.Close())
			if err != nil {
				return false, "could not confirm directory durability"
			}
		} else if !errors.Is(e, fs.ErrExist) {
			return false, "exclusive create failed; inspect the target"
		}
	}
	file, err := root.Open(f.Path)
	if err != nil {
		return false, "effect not verifiable; inspect target before authorizing a retry"
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(f.Content)) {
		return false, "target differs; existing work was not overwritten"
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(len(f.Content))+1))
	if err != nil || string(content) != f.Content {
		return false, "target differs; existing work was not overwritten"
	}
	return true, ""
}
