package jsoncheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// UniqueObjectKeys rejects ambiguous JSON before decoding into structs or maps.
// encoding/json otherwise silently keeps the last occurrence of a key.
func UniqueObjectKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := walk(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("trailing JSON value")
		}
		return err
	}
	return nil
}

func walk(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]bool)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("JSON object key is not a string")
			}
			if seen[key] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = true
			if err := walk(decoder); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := walk(decoder); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", delimiter)
	}
	end, err := decoder.Token()
	if err != nil {
		return err
	}
	if end != json.Delim(delimiter+2) { // '{' -> '}' and '[' -> ']'
		return fmt.Errorf("unexpected JSON closing delimiter %v", end)
	}
	return nil
}
