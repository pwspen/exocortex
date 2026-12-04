package history

import (
	"errors"
	"os"
)

// CopyTo writes a consistent copy of the database to path, which must not
// exist, while other connections keep using it. VACUUM INTO reads one
// snapshot, so the copy never omits a WAL transaction the way copying the
// file would.
func (s *Store) CopyTo(path string) error {
	if _, err := os.Stat(path); err == nil {
		return errors.New(path + " exists")
	}
	if _, err := s.db.Exec("VACUUM INTO ?", path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// MoveWorktrees rewrites the worktree of every chat under the old repo path
// to the new one, for a history restored on a machine with another layout.
// It returns how many chats changed.
func (s *Store) MoveWorktrees(oldRepo, newRepo string) (int, error) {
	res, err := s.db.Exec(`UPDATE chats SET data=json_set(data,'$.worktree',?2||substr(json_extract(data,'$.worktree'),length(?1)+1))
 WHERE substr(json_extract(data,'$.worktree'),1,length(?1))=?1`, oldRepo+"/", newRepo+"/")
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
