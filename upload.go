package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const maxUploadBytes = 64 << 20

type uploadHandler struct {
	dir string
}

func newUploadHandler(dir string) (*uploadHandler, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, err
	}
	return &uploadHandler{dir: abs}, nil
}

func (u *uploadHandler) handle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		http.Error(w, "no file", http.StatusBadRequest)
		return
	}

	paths := make([]string, 0, len(files))
	for index, header := range files {
		path, err := u.save(header, index)
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		paths = append(paths, path)
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Files []string `json:"files"`
	}{Files: paths})
}

func (u *uploadHandler) save(header *multipart.FileHeader, index int) (string, error) {
	name := safeFileName(header.Filename)
	path := filepath.Join(u.dir, fmt.Sprintf("%d-%d-%s", time.Now().UnixNano(), index, name))
	in, err := header.Open()
	if err != nil {
		return "", fmt.Errorf("cannot read upload")
	}
	defer in.Close()

	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", fmt.Errorf("cannot store upload")
	}
	n, copyErr := io.Copy(out, io.LimitReader(in, maxUploadBytes+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("cannot store upload")
	}
	if n > maxUploadBytes {
		_ = os.Remove(path)
		return "", fmt.Errorf("file too large")
	}
	return path, nil
}

func safeFileName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var out strings.Builder
	count := 0
	for _, r := range base {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '.', r == '-', r == '_', r == ' ':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
		count++
		if count >= 100 {
			break
		}
	}
	cleaned := strings.Trim(out.String(), ". ")
	if cleaned == "" {
		return "file"
	}
	return cleaned
}
