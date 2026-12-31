package checks

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// approvalFile is what `orbel approve` writes, and what `migrate` reads in production.
const approvalFile = "approved.json"

// writeApproved adds a migration to the project, or changes one, and approves it.
func (p project) writeApproved(name, sql string) error {
	return errors.Join(p.writeWithoutApproval(name, sql), p.approve(name, sql))
}

func (p project) writeWithoutApproval(name, sql string) error {
	return os.WriteFile(filepath.Join(p.migrations(), name), []byte(sql), 0o600)
}

// approve does for one migration what `orbel approve` does. Before step 13, a witness has no approval to change.
func (p project) approve(name, sql string) error {
	written, err := fs.ReadFile(os.DirFS(p.program.Directory), approvalFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	approval, migrations := map[string]json.RawMessage{}, map[string]string{}

	err = errors.Join(err, json.Unmarshal(written, &approval))
	if err == nil {
		err = json.Unmarshal(approval["migrations"], &migrations)
	}

	if err != nil {
		return err
	}

	hash := sha256.Sum256([]byte(sql))
	migrations[name] = hex.EncodeToString(hash[:])

	approval["migrations"], err = json.Marshal(migrations)
	if err != nil {
		return err
	}

	written, err = json.Marshal(approval)
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(p.program.Directory, approvalFile), written, 0o600)
}

// databaseFolder is the name that a project gives to the folder of its database, as in `migrations/postgresql/`. A
// project without an address uses SQLite.
func (p project) databaseFolder() string {
	scheme, _, hasAddress := strings.Cut(p.settings["DATABASE_URL"], "://")
	if !hasAddress {
		return "sqlite"
	}

	return scheme
}
