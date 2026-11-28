package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/jyablonski/homelab/tools/pkg/backup"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})))
	// Kubernetes sends SIGTERM on Job deadline or pod deletion; canceling the
	// context aborts in-flight multipart uploads instead of leaving parts behind.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}

	var err error
	switch args[0] {
	case "postgres":
		err = runPostgres(ctx, args[1:])
	case "file":
		err = runFile(ctx, args[1:])
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		usage(stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintf(stderr, "backup failed: %v\n", err)
		return 1
	}
	return 0
}

func runPostgres(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("postgres", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	destination := flags.String("destination", "./backups", destinationUsage)
	databases := flags.String("databases", "postgres,authentik,dagster", "comma-separated PostgreSQL database names")
	includeGlobals := flags.Bool("include-globals", true, "include PostgreSQL roles and other global objects")
	if err := flags.Parse(args); err != nil {
		return err
	}

	store, err := newStore(*destination)
	if err != nil {
		return err
	}
	manifest, err := (backup.PostgresBackup{
		Store:  store,
		Runner: backup.ExecCommandRunner{},
		Stderr: os.Stderr,
		Logger: slog.Default(),
	}).Run(ctx, backup.PostgresConfig{
		Databases:      splitList(*databases),
		IncludeGlobals: *includeGlobals,
		Environment:    postgresEnvironment(),
	})
	if err != nil {
		return err
	}

	fmt.Printf("PostgreSQL backup completed: %s/%s\n", manifest.Kind, manifest.RunID)
	return nil
}

func runFile(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("file", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	kind := flags.String("kind", "file", "backup kind used in the artifact path")
	sourcePath := flags.String("source", "", "path to the backup file")
	key := flags.String("key", "", "artifact filename; defaults to the source filename")
	destination := flags.String("destination", "./backups", destinationUsage)
	if err := flags.Parse(args); err != nil {
		return err
	}

	store, err := newStore(*destination)
	if err != nil {
		return err
	}
	manifest, err := (backup.FileBackup{Store: store, Logger: slog.Default()}).Run(ctx, *kind, *sourcePath, *key)
	if err != nil {
		return err
	}

	fmt.Printf("File backup completed: %s/%s\n", manifest.Kind, manifest.RunID)
	return nil
}

const destinationUsage = "local directory, or s3://bucket/prefix using BACKUP_S3_* environment variables"

// newStore picks the artifact store from the destination. S3 connection
// details come from the environment so credentials never appear in argv.
func newStore(destination string) (backup.Store, error) {
	if !strings.HasPrefix(destination, "s3://") {
		return backup.NewFilesystemStore(destination)
	}

	target, err := url.Parse(destination)
	if err != nil {
		return nil, fmt.Errorf("parse S3 destination %q: %w", destination, err)
	}
	return backup.NewS3Store(backup.S3Config{
		Endpoint:        os.Getenv("BACKUP_S3_ENDPOINT"),
		Region:          os.Getenv("BACKUP_S3_REGION"),
		Bucket:          target.Host,
		Prefix:          target.Path,
		AccessKeyID:     os.Getenv("BACKUP_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("BACKUP_S3_SECRET_ACCESS_KEY"),
	})
}

func postgresEnvironment() []string {
	var environment []string
	for _, key := range []string{"PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGSSLMODE"} {
		if value, ok := os.LookupEnv(key); ok {
			environment = append(environment, key+"="+value)
		}
	}
	return environment
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func usage(writer io.Writer) {
	fmt.Fprintln(writer, "Usage: homelab-backup <postgres|file> [options]")
	fmt.Fprintln(writer)
	fmt.Fprintln(writer, "--destination accepts a local directory or s3://bucket/prefix.")
	fmt.Fprintln(writer, "S3 destinations read BACKUP_S3_ENDPOINT, BACKUP_S3_REGION,")
	fmt.Fprintln(writer, "BACKUP_S3_ACCESS_KEY_ID, and BACKUP_S3_SECRET_ACCESS_KEY.")
}
