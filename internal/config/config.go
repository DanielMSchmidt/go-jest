package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/bmatcuk/doublestar/v4"
)

const FileName = ".go-jest.json"

type Config struct {
	IgnorePackages []string `json:"ignorePackages"`
	IgnoreTests    []string `json:"ignoreTests"`
	WatchIgnore    []string `json:"watchIgnore"`
}

func Load(root string) (Config, error) {
	path := filepath.Join(root, FileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func MatchesAny(patterns []string, target string) bool {
	if len(patterns) == 0 {
		return false
	}

	normalized := filepath.ToSlash(target)
	for _, pattern := range patterns {
		if pattern == "" {
			continue
		}
		ok, err := doublestar.Match(pattern, normalized)
		if err == nil && ok {
			return true
		}
	}

	return false
}
