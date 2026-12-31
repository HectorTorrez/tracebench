package main

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestGoHasNoComments(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".go" {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files := token.NewFileSet()
		file := files.AddFile(path, -1, len(src))
		var s scanner.Scanner
		s.Init(file, src, nil, scanner.ScanComments)
		for {
			pos, tok, text := s.Scan()
			if tok == token.EOF {
				return nil
			}
			if tok == token.COMMENT && !strings.HasPrefix(text, "//go:") {
				t.Errorf("%s: remove the comment %q", files.Position(pos), text)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestScriptsAndConfigHaveNoComments(t *testing.T) {
	comment := regexp.MustCompile(`^\s*#|\s# `)
	allowed := regexp.MustCompile(`^#!|^\s*# shellcheck |uses: \S+@[0-9a-f]{40} # v[0-9.]+$`)
	for _, pattern := range []string{
		"internal/api/*.sh", "../../scripts/*.sh", "../../.github/workflows/*.yml", "../../pnpm-workspace.yaml",
		"../../Dockerfile", "../../examples/*/Dockerfile", "../../Makefile", "../../.dockerignore", "../../.env.example",
	} {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == 0 {
			t.Errorf("%s matches no files", pattern)
		}
		for _, path := range paths {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(src), "\n") {
				if comment.MatchString(line) && !allowed.MatchString(line) {
					t.Errorf("%s:%d: remove the comment %q", path, i+1, line)
				}
			}
		}
	}
}

func TestStylesHaveNoComments(t *testing.T) {
	comment := regexp.MustCompile(`(?s)/\*.*?\*/`)
	seen := 0
	err := filepath.WalkDir("../web/src", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".css" {
			return err
		}
		seen++
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, text := range comment.FindAllString(string(src), -1) {
			t.Errorf("%s: remove the comment %q", path, text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen == 0 {
		t.Error("found no styles")
	}
}
