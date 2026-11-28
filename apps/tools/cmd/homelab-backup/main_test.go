package main

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"github.com/jyablonski/homelab/tools/pkg/backup"
)

func TestSplitListTrimsAndDropsEmptyValues(t *testing.T) {
	got := splitList(" postgres, authentik ,, dagster ")
	want := []string{"postgres", "authentik", "dagster"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("splitList() = %#v, want %#v", got, want)
	}
}

func TestPostgresEnvironmentIncludesConfiguredVariables(t *testing.T) {
	t.Setenv("PGHOST", "postgres.example")
	t.Setenv("PGPASSWORD", "not-checked-in")
	t.Setenv("UNRELATED", "ignored")

	got := postgresEnvironment()
	if !reflect.DeepEqual(got, []string{"PGHOST=postgres.example", "PGPASSWORD=not-checked-in"}) {
		t.Fatalf("postgresEnvironment() = %#v", got)
	}
}

func TestRunFileCreatesBackup(t *testing.T) {
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "config.tar")
	if err := os.WriteFile(sourcePath, []byte("backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputDir := t.TempDir()

	if err := runFile(context.Background(), []string{"--kind", "home-assistant", "--source", sourcePath, "--destination", outputDir}); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(filepath.Join(outputDir, "home-assistant"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one backup run directory, found %d", len(entries))
	}
}

func TestRunFileReportsBackupErrors(t *testing.T) {
	err := runFile(context.Background(), []string{"--source", filepath.Join(t.TempDir(), "missing")})
	if err == nil || !strings.Contains(err.Error(), "open backup source") {
		t.Fatalf("expected missing source error, got %v", err)
	}
}

func TestRunPostgresCreatesBackupWithCommandOnPath(t *testing.T) {
	binDir := t.TempDir()
	pgDump := filepath.Join(binDir, "pg_dump")
	if err := os.WriteFile(pgDump, []byte("#!/bin/sh\nprintf 'dump'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := runPostgres(context.Background(), []string{
		"--databases", "postgres",
		"--include-globals=false",
		"--destination", t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRunPostgresReportsInvalidBackupConfiguration(t *testing.T) {
	err := runPostgres(context.Background(), []string{"--databases", "", "--destination", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "at least one PostgreSQL database") {
		t.Fatalf("expected missing database error, got %v", err)
	}
}

func TestUsageWritesCommandHelp(t *testing.T) {
	var output strings.Builder
	usage(&output)
	if !strings.Contains(output.String(), "homelab-backup <postgres|file>") {
		t.Fatalf("unexpected usage output: %q", output.String())
	}
}

func TestRunReturnsExpectedExitCodes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
	}{
		{name: "missing command", want: 2},
		{name: "unknown command", args: []string{"unknown"}, want: 2},
		{name: "help", args: []string{"help"}, want: 0},
		{name: "command error", args: []string{"file", "--source", filepath.Join(t.TempDir(), "missing")}, want: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			if got := run(context.Background(), tt.args, &stdout, &stderr); got != tt.want {
				t.Fatalf("run(%v) = %d, want %d", tt.args, got, tt.want)
			}
		})
	}
}

func TestNewStoreSelectsS3FromDestination(t *testing.T) {
	t.Setenv("BACKUP_S3_ENDPOINT", "https://s3.us-west-004.backblazeb2.com")
	t.Setenv("BACKUP_S3_REGION", "us-west-004")
	t.Setenv("BACKUP_S3_ACCESS_KEY_ID", "key")
	t.Setenv("BACKUP_S3_SECRET_ACCESS_KEY", "secret")

	store, err := newStore("s3://homelab-backups/tools")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.(*backup.S3Store); !ok {
		t.Fatalf("newStore() = %T, want *backup.S3Store", store)
	}

	store, err = newStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.(*backup.FilesystemStore); !ok {
		t.Fatalf("newStore() = %T, want *backup.FilesystemStore", store)
	}
}

func TestNewStoreRequiresS3Environment(t *testing.T) {
	t.Setenv("BACKUP_S3_ENDPOINT", "")
	t.Setenv("BACKUP_S3_ACCESS_KEY_ID", "")
	t.Setenv("BACKUP_S3_SECRET_ACCESS_KEY", "")

	if _, err := newStore("s3://homelab-backups/tools"); err == nil {
		t.Fatal("expected missing S3 credentials to be rejected")
	}
	if _, err := newStore("s3://bad host/tools"); err == nil {
		t.Fatal("expected malformed S3 destination to be rejected")
	}
}

func TestRunPostgresUploadsToS3Destination(t *testing.T) {
	s3Backend := s3mem.New()
	if err := s3Backend.CreateBucket("homelab-backups"); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(gofakes3.New(s3Backend).Server())
	defer server.Close()
	t.Setenv("BACKUP_S3_ENDPOINT", server.URL)
	t.Setenv("BACKUP_S3_REGION", "us-east-1")
	t.Setenv("BACKUP_S3_ACCESS_KEY_ID", "key")
	t.Setenv("BACKUP_S3_SECRET_ACCESS_KEY", "secret")

	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "pg_dump"), []byte("#!/bin/sh\nprintf 'dump'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	if err := runPostgres(context.Background(), []string{
		"--databases", "postgres",
		"--include-globals=false",
		"--destination", "s3://homelab-backups/tools",
	}); err != nil {
		t.Fatal(err)
	}

	objects, err := s3Backend.ListBucket("homelab-backups", &gofakes3.Prefix{}, gofakes3.ListBucketPage{})
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, object := range objects.Contents {
		keys = append(keys, object.Key)
	}
	if len(keys) != 2 || !strings.HasPrefix(keys[0], "tools/postgres/") {
		t.Fatalf("unexpected uploaded keys: %v", keys)
	}
}
