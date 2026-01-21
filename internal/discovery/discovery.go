package discovery

import (
	"bufio"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/danielmschmidt/go-jest/internal/config"
)

const CacheFileName = ".go-jest-cache.json"

type Package struct {
	ImportPath string
	Dir        string
}

type CacheEntry struct {
	Hash      string    `json:"hash"`
	Tests     []string  `json:"tests"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Cache struct {
	Packages map[string]CacheEntry `json:"packages"`
}

type Discovery struct {
	Root   string
	Config config.Config
	runCmd CommandRunner
}

type CommandRunner func(dir string, name string, args ...string) ([]byte, error)

func New(root string, cfg config.Config) *Discovery {
	return &Discovery{Root: root, Config: cfg, runCmd: defaultRunCmd}
}

func (d *Discovery) LoadCache() (Cache, error) {
	path := filepath.Join(d.Root, CacheFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Cache{Packages: map[string]CacheEntry{}}, nil
		}
		return Cache{}, err
	}

	var cache Cache
	if err := json.Unmarshal(data, &cache); err != nil {
		return Cache{}, err
	}
	if cache.Packages == nil {
		cache.Packages = map[string]CacheEntry{}
	}

	return cache, nil
}

func (d *Discovery) SaveCache(cache Cache) error {
	path := filepath.Join(d.Root, CacheFileName)
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (d *Discovery) ListPackages() ([]Package, error) {
	output, err := d.command("go", "list", "-f", "{{.ImportPath}}::{{.Dir}}", "./...")
	if err != nil {
		return nil, fmt.Errorf("list packages: %w", err)
	}

	var packages []Package
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "::", 2)
		if len(parts) != 2 {
			continue
		}
		if config.MatchesAny(d.Config.IgnorePackages, parts[0]) {
			continue
		}
		packages = append(packages, Package{ImportPath: parts[0], Dir: parts[1]})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan packages: %w", err)
	}

	return packages, nil
}

func (d *Discovery) RefreshCache(pkgs []Package, cache Cache) (Cache, []string, map[string][]string, error) {
	if cache.Packages == nil {
		cache.Packages = map[string]CacheEntry{}
	}

	testsByPackage := map[string][]string{}
	var allTests []string

	for _, pkg := range pkgs {
		hash, err := d.hashPackage(pkg)
		if err != nil {
			return cache, nil, nil, err
		}

		entry, ok := cache.Packages[pkg.ImportPath]
		if !ok || entry.Hash != hash {
			tests, err := d.discoverTests(pkg)
			if err != nil {
				return cache, nil, nil, err
			}
			entry = CacheEntry{Hash: hash, Tests: tests, UpdatedAt: time.Now()}
			cache.Packages[pkg.ImportPath] = entry
		}

		var visible []string
		for _, test := range entry.Tests {
			full := fmt.Sprintf("%s.%s", pkg.ImportPath, test)
			if config.MatchesAny(d.Config.IgnoreTests, full) {
				continue
			}
			visible = append(visible, full)
			allTests = append(allTests, full)
		}
		testsByPackage[pkg.ImportPath] = visible
	}

	sort.Strings(allTests)
	return cache, allTests, testsByPackage, nil
}

func (d *Discovery) discoverTests(pkg Package) ([]string, error) {
	output, err := d.command("go", "test", "-list", ".", pkg.ImportPath)
	if err != nil {
		return nil, fmt.Errorf("list tests for %s: %w", pkg.ImportPath, err)
	}

	var tests []string
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "ok ") {
			continue
		}
		if strings.HasPrefix(line, "Test") || strings.HasPrefix(line, "Fuzz") || strings.HasPrefix(line, "Example") {
			tests = append(tests, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan tests: %w", err)
	}

	return tests, nil
}

func (d *Discovery) hashPackage(pkg Package) (string, error) {
	var files []string
	err := filepath.WalkDir(pkg.Dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			if name == ".git" || name == "vendor" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	for _, extra := range []string{"go.mod", "go.sum"} {
		extraPath := filepath.Join(d.Root, extra)
		if _, err := os.Stat(extraPath); err == nil {
			files = append(files, extraPath)
		}
	}

	sort.Strings(files)
	hash := md5.New()
	for _, path := range files {
		if err := hashFile(hash, path); err != nil {
			return "", err
		}
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func hashFile(hash io.Writer, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	return nil
}

func (d *Discovery) command(name string, args ...string) ([]byte, error) {
	if d.runCmd == nil {
		d.runCmd = defaultRunCmd
	}
	return d.runCmd(d.Root, name, args...)
}

func defaultRunCmd(dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	return cmd.Output()
}
