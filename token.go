package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func configDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "term-share"), nil
}

func resolveToken(explicit string) (token string, path string, generated bool, err error) {
	if explicit == "" {
		explicit = os.Getenv("TERM_SHARE_TOKEN")
	}
	if explicit != "" {
		return explicit, "", false, nil
	}

	dir, err := configDir()
	if err != nil {
		return "", "", false, err
	}
	path = filepath.Join(dir, "token")
	data, err := os.ReadFile(path)
	if err == nil {
		token = strings.TrimSpace(string(data))
		if len(token) < 16 {
			return "", path, false, fmt.Errorf("token in %s is too short", path)
		}
		return token, path, false, nil
	}
	if !os.IsNotExist(err) {
		return "", path, false, err
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", path, false, err
	}
	token = base64.RawURLEncoding.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", path, false, err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", path, false, err
	}
	return token, path, true, nil
}
