package cabinet

import (
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"os"
	"path/filepath"
	"testing"
)

func TestAccountsRequireUniqueIdentitiesAndAdministrator(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), 10)
	if err != nil {
		t.Fatal(err)
	}
	admin := Account{"admin", "Администратор", "admin", string(hash)}
	file := filepath.Join(t.TempDir(), "accounts.json")
	cases := []struct {
		accounts []Account
		valid    bool
	}{{[]Account{admin}, true}, {[]Account{admin, admin}, false}, {[]Account{{"ed", "Редактор", "editor", string(hash)}}, false}, {[]Account{{"admin", "Admin", "owner", string(hash)}}, false}, {[]Account{{"admin", "Admin", "admin", "plaintext"}}, false}}
	for _, c := range cases {
		data, _ := json.Marshal(Accounts{c.accounts})
		os.WriteFile(file, data, 0600)
		_, err := LoadAccounts(file)
		if (err == nil) != c.valid {
			t.Errorf("valid=%t err=%v", c.valid, err)
		}
	}
	if accounts, err := LoadAccounts(""); err != nil || len(accounts) != 0 {
		t.Fatal(accounts, err)
	}
}
