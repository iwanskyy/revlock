package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"revlock/internal/scan"
)

func TestLastBase(t *testing.T) {
	for text, want := range map[string]string{
		"FROM node:22\n": "node:22",
		"ARG V=22\nFROM node:${V}-slim AS b\nRUN x\nFROM b\n":                 "node:22-slim",
		"FROM --platform=linux/amd64 golang:1.24 AS b\nFROM debian:12\nCMD x": "debian:12 static",
		"# nothing\n": "",
	} {
		n, _, static := lastBase(text)
		if static {
			n += " static"
		}
		if n != want {
			t.Errorf("%q: %q", text, n)
		}
	}
}

func TestNewer(t *testing.T) {
	for n, w := range map[string]string{"node:16-alpine": "node:24-alpine", "node:24": "", "python:3.8.2-slim-buster": "python:3.13-slim", "my/app:1": ""} {
		if _, got := newer(n); got != w {
			t.Error(n, got)
		}
	}
}

func TestCompareBases(t *testing.T) {
	ctx, e := context.Background(), machine(t)
	r := laneProject(t, e)
	if _, err := e.CompareBases(ctx, r); err == nil {
		t.Fatal("it asked without the person's yes")
	}
	os.WriteFile(filepath.Join(r.Path, "Dockerfile"), []byte("FROM node:22\n"), 0o644)
	asked := 0
	for _, x := range []struct {
		name  string
		holes int
	}{{"node:22", 40}, {"node:22-alpine", 2}, {"node:22-slim", 9}} {
		e.noteAdvice(ctx, "base signed "+x.name, BaseSeen{Name: x.name, Holes: x.holes, Packages: 9})
	}
	b, err := e.compareBases(ctx, r, func(_ context.Context, n, _ string) (*scan.Remote, error) {
		asked++
		return nil, errors.New("no such image")
	})
	if err != nil || len(b.List) != 1 || b.List[0].Best != "node:22-alpine" || len(b.List[0].Others) != 2 || asked != 1 {
		t.Fatalf("%+v %v %d", b, err, asked)
	}
	if e.LastBases(ctx, r) == nil {
		t.Error("it was not kept")
	}
}
