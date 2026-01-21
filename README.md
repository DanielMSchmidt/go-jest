# go-jest

Go terminal UI test runner inspired by Jest. It runs `go test` across all packages, watches for changes, and lets you focus on failing or selected tests.

## Features

- Modes: all tests, only failing tests, and focused selection
- Searchable multi-select test picker (`package.TestName`)
- Per-package test discovery cache with staleness hashing (MD5)
- Panic detection via `go test -json`
- Glob-based ignores for packages, tests, and watched files

## Requirements

- Go 1.21+

## Installation

- GitHub Releases: download the archive for your OS/arch, extract it, and move `go-jest` into your `PATH`.
- From source (in this repo):

```bash
go install ./cmd/go-jest
```

- From a module path (replace with your fork/module):

```bash
go install github.com/danielmschmidt/go-jest/cmd/go-jest@latest
```

## Usage

```bash
go run ./cmd/go-jest
```

Keys:
- `a` run all tests
- `o` run only failing tests
- `f` open filter and select tests
- `q` quit

## Config

Create `.go-jest.json` in the repo root.
```json
{
  "ignorePackages": ["internal/**"],
  "ignoreTests": ["example/pkg.TestFlaky*"],
  "watchIgnore": ["dist/**"]
}
```

Globs apply to:
- `ignorePackages`: Go import paths (for example `go-jest/internal/**`)
- `ignoreTests`: `package.TestName`
- `watchIgnore`: paths relative to the repo root

## Cache

Discovery results are stored in `.go-jest-cache.json`. 
Each package is hashed based on:

- `*.go` and `*_test.go` files in the package directory
- `go.mod` and `go.sum`

Discovery runs only for packages whose hash has changed.

## Notes

- This project does not persist session state (mode and selections reset on restart).
- Failing tests are identified from `go test -json` output and panic detection.

## Development

```bash
go test ./...
```
