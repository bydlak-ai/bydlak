// Package managedskills keeps explicitly installed, single-file Git skills in a
// trusted private database. Scope is empty for global or an absolute checkout path.
package managedskills

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }
type Entry struct {
	Scope, Name, Source, Branch, Revision, Instructions, Checked, Updated string
	Pinned                                                                bool
}

type Update struct {
	Scope, Name, OldRevision, Revision, Updated string
}

func Open(path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("expected absolute private database path")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS managed_skills(scope TEXT NOT NULL,name TEXT NOT NULL,source TEXT NOT NULL,branch TEXT NOT NULL,revision TEXT NOT NULL,instructions TEXT NOT NULL,checked TEXT NOT NULL,updated TEXT NOT NULL,pinned INTEGER NOT NULL,prev TEXT NOT NULL DEFAULT '',prev_body TEXT NOT NULL DEFAULT '',PRIMARY KEY(scope,name))`)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db}, nil
}
func (s *Store) Close() error { return s.db.Close() }

var nameRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var oidRE = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func snapshot(ctx context.Context, src, branch string) (string, string, error) {
	ref := "refs/heads/" + branch
	if IsRemoteSource(src) {
		return remoteSnapshot(ctx, src, ref)
	}
	if !filepath.IsAbs(src) {
		return "", "", errors.New("expected an absolute checkout or an HTTPS Git URL without credentials")
	}
	info, e := os.Stat(filepath.Join(src, ".git"))
	if e != nil {
		return "", "", e
	}
	if !info.IsDir() {
		return "", "", errors.New("expected standalone local checkout")
	}
	return readSnapshot(gitRunner(ctx, filepath.Join(src, ".git"), localGitEnv), ref)
}

func gitRunner(ctx context.Context, dir string, env []string) func(...string) (string, error) {
	return func(args ...string) (string, error) {
		c := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "-c", "core.hooksPath=/dev/null", "--git-dir", dir}, args...)...)
		c.Env = env
		b, err := c.Output()
		return string(b), err
	}
}

func readSnapshot(git func(...string) (string, error), ref string) (string, string, error) {
	if _, e := git("check-ref-format", ref); e != nil {
		return "", "", e
	}
	r, e := git("rev-parse", "--verify", ref+"^{commit}")
	if e != nil {
		return "", "", e
	}
	r = strings.TrimSpace(r)
	if !oidRE.MatchString(r) {
		return "", "", errors.New("invalid commit")
	}
	tree, e := git("ls-tree", r, "--", "SKILL.md")
	if e != nil {
		return "", "", e
	}
	f := strings.Fields(tree)
	if len(f) != 4 || f[0] != "100644" && f[0] != "100755" || f[1] != "blob" || !oidRE.MatchString(f[2]) {
		return "", "", errors.New("missing regular SKILL.md")
	}
	size, e := git("cat-file", "-s", f[2])
	if e != nil {
		return "", "", e
	}
	n, e := strconv.Atoi(strings.TrimSpace(size))
	if e != nil || n < 1 || n > 1<<20 {
		return "", "", errors.New("invalid skill size")
	}
	body, e := git("cat-file", "blob", f[2])
	if e != nil {
		return "", "", e
	}
	if !utf8.ValidString(body) || strings.TrimSpace(body) == "" || strings.ContainsRune(body, 0) {
		return "", "", errors.New("expected text instructions")
	}
	return r, body, nil
}
func stamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func (s *Store) Install(ctx context.Context, scope, name, source, branch string) error {
	if scope != "" && (!filepath.IsAbs(scope) || scope != filepath.Clean(scope)) || !nameRE.MatchString(name) {
		return errors.New("invalid scope or name")
	}
	r, b, e := snapshot(ctx, source, branch)
	if e != nil {
		return e
	}
	t := stamp()
	_, e = s.db.ExecContext(ctx, `INSERT INTO managed_skills(scope,name,source,branch,revision,instructions,checked,updated,pinned) VALUES(?,?,?,?,?,?,?,?,0)`, scope, name, source, branch, r, b, t, t)
	return e
}

// List reads cached snapshots only. Checkout entries precede global entries of the same name.
func (s *Store) List(ctx context.Context, scope string) ([]Entry, error) {
	return s.list(ctx, `WHERE scope='' OR scope=?`, scope)
}

// Cached returns the snapshots for all scopes without consulting any sources.
func (s *Store) Cached(ctx context.Context) ([]Entry, error) {
	return s.list(ctx, "")
}

func (s *Store) list(ctx context.Context, where string, args ...any) ([]Entry, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT scope,name,source,branch,revision,instructions,checked,updated,pinned FROM managed_skills `+where+` ORDER BY name,scope DESC`, args...)
	if e != nil {
		return nil, e
	}
	defer func() { _ = rows.Close() }()
	var out []Entry
	for rows.Next() {
		var v Entry
		if e = rows.Scan(&v.Scope, &v.Name, &v.Source, &v.Branch, &v.Revision, &v.Instructions, &v.Checked, &v.Updated, &v.Pinned); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) Pin(ctx context.Context, scope, name string, pinned bool) error {
	return changed(s.db.ExecContext(ctx, `UPDATE managed_skills SET pinned=? WHERE scope=? AND name=?`, pinned, scope, name))
}
func changed(r sql.Result, e error) error {
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e == nil && n != 1 {
		return errors.New("no matching managed revision")
	}
	return e
}
func (s *Store) Rollback(ctx context.Context, scope, name string) error {
	return changed(s.db.ExecContext(ctx, `UPDATE managed_skills SET revision=prev,instructions=prev_body,prev='',prev_body='',pinned=1,updated=? WHERE scope=? AND name=? AND prev<>''`, stamp(), scope, name))
}

// Startup checks explicit installs only. Failures are diagnostics, not grounds
// to discard the cached skill or abort checks of the remaining entries.
func (s *Store) Startup(ctx context.Context, scope string) error {
	_, err := s.CheckStartup(ctx, scope)
	return err
}

// CheckStartup reports only revisions actually written by this startup.
func (s *Store) CheckStartup(ctx context.Context, scope string) ([]Update, error) {
	entries, e := s.List(ctx, scope)
	if e != nil {
		return nil, e
	}
	var updates []Update
	var failures []error
	for _, v := range entries {
		if v.Pinned {
			continue
		}
		r, b, fetch := snapshot(ctx, v.Source, v.Branch)
		t := stamp()
		if fetch != nil || r == v.Revision {
			_, e = s.db.ExecContext(ctx, `UPDATE managed_skills SET checked=? WHERE scope=? AND name=? AND revision=? AND pinned=0`, t, v.Scope, v.Name, v.Revision)
		} else {
			var result sql.Result
			result, e = s.db.ExecContext(ctx, `UPDATE managed_skills SET prev=revision,prev_body=instructions,revision=?,instructions=?,checked=?,updated=? WHERE scope=? AND name=? AND revision=? AND pinned=0`, r, b, t, t, v.Scope, v.Name, v.Revision)
			if e == nil {
				var n int64
				n, e = result.RowsAffected()
				if n == 1 {
					updates = append(updates, Update{Scope: v.Scope, Name: v.Name, OldRevision: v.Revision, Revision: r, Updated: t})
				}
			}
		}
		if err := errors.Join(fetch, e); err != nil {
			failures = append(failures, fmt.Errorf("%s (%s): %w", v.Name, v.Scope, err))
		}
	}
	return updates, errors.Join(failures...)
}
