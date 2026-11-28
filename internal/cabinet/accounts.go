// Package cabinet supplies local cabinet accounts. Business approver roles are
// unrelated to these administrative permissions.
package cabinet

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"

	"approvalrouter/internal/jsoncheck"
	"golang.org/x/crypto/bcrypt"
)

type Account struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	PasswordHash string `json:"password_hash"`
}
type Accounts struct {
	Accounts []Account `json:"accounts"`
}

var accountID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,80}$`)

func (a Account) Validate() error {
	cost, err := bcrypt.Cost([]byte(a.PasswordHash))
	if !accountID.MatchString(a.ID) || a.Name == "" || len(a.Name) > 200 || (a.Role != "editor" && a.Role != "admin") || err != nil || cost < 10 || cost > 14 {
		return errors.New("invalid cabinet account: ID, name, role or bcrypt hash")
	}
	return nil
}
func LoadAccounts(path string) ([]Account, error) {
	if path == "" {
		return []Account{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, errors.New("cabinet accounts file exceeds 64 KiB")
	}
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var file Accounts
	if err = d.Decode(&file); err != nil {
		return nil, err
	}
	var trailing any
	if d.Decode(&trailing) != io.EOF {
		return nil, errors.New("trailing accounts data")
	}
	if len(file.Accounts) == 0 || len(file.Accounts) > 100 {
		return nil, errors.New("accounts file requires 1 to 100 accounts")
	}
	seen := map[string]bool{}
	admin := false
	for _, a := range file.Accounts {
		if err = a.Validate(); err != nil {
			return nil, err
		}
		if seen[a.ID] {
			return nil, errors.New("duplicate account ID")
		}
		seen[a.ID] = true
		admin = admin || a.Role == "admin"
	}
	if !admin {
		return nil, errors.New("accounts file needs an administrator")
	}
	return file.Accounts, nil
}
