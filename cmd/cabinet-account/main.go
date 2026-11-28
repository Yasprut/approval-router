// cabinet-account creates or updates one local account without accepting a
// plaintext password as a command-line argument. Read the password from stdin.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"approvalrouter/internal/cabinet"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	file := flag.String("file", "", "accounts JSON path")
	id := flag.String("id", "", "login ID")
	name := flag.String("name", "", "display name")
	role := flag.String("role", "editor", "editor or admin")
	flag.Parse()
	if *file == "" {
		return fmt.Errorf("-file is required")
	}
	password, err := io.ReadAll(io.LimitReader(os.Stdin, 74))
	if err != nil {
		return err
	}
	password = []byte(strings.TrimRight(string(password), "\r\n"))
	if len(password) < 8 || len(password) > 72 {
		return fmt.Errorf("password must have 8 to 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword(password, 10)
	if err != nil {
		return err
	}
	account := cabinet.Account{ID: *id, Name: *name, Role: *role, PasswordHash: string(hash)}
	if err = account.Validate(); err != nil {
		return err
	}
	var accounts []cabinet.Account
	if _, err = os.Stat(*file); err == nil {
		accounts, err = cabinet.LoadAccounts(*file)
		if err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	found := false
	for i, a := range accounts {
		if a.ID == account.ID {
			accounts[i] = account
			found = true
		}
	}
	if !found {
		accounts = append(accounts, account)
	}
	hasAdmin := false
	for _, a := range accounts {
		hasAdmin = hasAdmin || a.Role == "admin"
	}
	if !hasAdmin {
		return fmt.Errorf("create the first account with -role admin")
	}
	data, err := json.MarshalIndent(cabinet.Accounts{Accounts: accounts}, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(*file), ".cabinet-accounts-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), *file); err != nil {
		return err
	}
	fmt.Printf("Account %s (%s) saved. Restart routerd to load the accounts file.\n", account.ID, account.Role)
	return nil
}
