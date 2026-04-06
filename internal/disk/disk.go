package disk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var DefaultCleanTargets = []string{".venv", "venv", "node_modules", ".cache"}

type CleanResult struct {
	Removed    []string
	FreedBytes int64
}

func DirSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}

	if !info.IsDir() {
		return info.Size(), nil
	}

	var total int64
	err = filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}

		if current != path && entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if !entry.Type().IsRegular() {
			return nil
		}

		fileInfo, err := entry.Info()
		if err != nil {
			return nil
		}

		total += fileInfo.Size()
		return nil
	})

	if err != nil {
		return 0, err
	}

	return total, nil
}

func CleanProjectRoot(projectPath string, targets []string) (CleanResult, error) {
	if len(targets) == 0 {
		targets = DefaultCleanTargets
	}

	result := CleanResult{Removed: make([]string, 0, len(targets))}
	errs := make([]error, 0)

	for _, target := range targets {
		if target == "" {
			continue
		}

		targetPath := filepath.Join(projectPath, target)
		info, err := os.Lstat(targetPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", target, err))
			continue
		}

		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}

		size, err := DirSize(targetPath)
		if err == nil {
			result.FreedBytes += size
		}

		if err := os.RemoveAll(targetPath); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", target, err))
			continue
		}

		result.Removed = append(result.Removed, target)
	}

	if len(errs) > 0 {
		return result, errors.Join(errs...)
	}

	return result, nil
}

func HumanBytes(size int64) string {
	if size < 0 {
		size = 0
	}

	const unit = 1024
	value := float64(size)
	units := []string{"B", "K", "M", "G", "T", "P"}
	idx := 0
	for value >= unit && idx < len(units)-1 {
		value /= unit
		idx++
	}

	if idx == 0 {
		return fmt.Sprintf("%dB", size)
	}

	if value >= 10 {
		return fmt.Sprintf("%.0f%s", value, units[idx])
	}

	return fmt.Sprintf("%.1f%s", value, units[idx])
}
