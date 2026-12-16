package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnsurePrivateDir creates or normalizes a private application state directory with 0700 permissions.
func EnsurePrivateDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return "", errors.New("state directory path must not be empty")
	}
	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve state directory %q: %w", trimmed, err)
	}
	absDir = filepath.Clean(absDir)

	if err := os.MkdirAll(absDir, 0o700); err != nil {
		return "", fmt.Errorf("create state directory %q: %w", absDir, err)
	}
	if err := os.Chmod(absDir, 0o700); err != nil {
		return "", fmt.Errorf("secure state directory permissions %q: %w", absDir, err)
	}
	resolved, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return "", fmt.Errorf("canonicalize state directory %q: %w", absDir, err)
	}
	return filepath.Clean(resolved), nil
}

// ResolveUnderDir safely resolves relPath strictly beneath baseDir, blocking traversal and prefix-collision bypasses.
func ResolveUnderDir(baseDir, relPath string) (string, error) {
	if strings.TrimSpace(baseDir) == "" {
		return "", errors.New("base directory must not be empty")
	}
	if strings.TrimSpace(relPath) == "" {
		return "", errors.New("relative path must not be empty")
	}
	if strings.ContainsRune(relPath, '\x00') || strings.ContainsRune(relPath, '\\') {
		return "", errors.New("invalid characters in relative path")
	}
	if filepath.IsAbs(relPath) {
		return "", errors.New("absolute relative path is not allowed")
	}
	cleanRel := filepath.Clean(relPath)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", errors.New("path traversal is not allowed")
	}

	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	cleanBase := filepath.Clean(absBase)
	if resolvedBase, err := filepath.EvalSymlinks(cleanBase); err == nil {
		cleanBase = filepath.Clean(resolvedBase)
	}

	candidate := filepath.Clean(filepath.Join(cleanBase, cleanRel))
	requiredPrefix := cleanBase + string(filepath.Separator)
	if !strings.HasPrefix(candidate, requiredPrefix) {
		return "", errors.New("resolved path escapes base directory")
	}

	// Verify any existing ancestor does not symlink outside cleanBase.
	if err := ensureExistingAncestorsInside(cleanBase, candidate); err != nil {
		return "", err
	}
	return candidate, nil
}

func ensureExistingAncestorsInside(cleanBase, candidate string) error {
	requiredPrefix := cleanBase + string(filepath.Separator)
	cur := candidate
	for cur != cleanBase {
		if _, err := os.Lstat(cur); err == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return fmt.Errorf("canonicalize path %q: %w", cur, err)
			}
			realCur = filepath.Clean(realCur)
			if realCur != cleanBase && !strings.HasPrefix(realCur, requiredPrefix) {
				return errors.New("symlink target escapes base directory")
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}
