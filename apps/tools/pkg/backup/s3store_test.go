package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

const testBucket = "homelab-backups"

func newFakeS3(t *testing.T) (*s3mem.Backend, string) {
	t.Helper()
	backend := s3mem.New()
	if err := backend.CreateBucket(testBucket); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(server.Close)
	return backend, server.URL
}

func newTestS3Store(t *testing.T, endpoint, bucket, prefix string) *S3Store {
	t.Helper()
	store, err := NewS3Store(S3Config{
		Endpoint:        endpoint,
		Region:          "us-east-1",
		Bucket:          bucket,
		Prefix:          prefix,
		AccessKeyID:     "test-key",
		SecretAccessKey: "test-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func readObject(t *testing.T, backend *s3mem.Backend, key string) []byte {
	t.Helper()
	object, err := backend.GetObject(testBucket, key, nil)
	if err != nil {
		t.Fatalf("get object %q: %v", key, err)
	}
	defer object.Contents.Close()
	data, err := io.ReadAll(object.Contents)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNewS3StoreValidatesConfig(t *testing.T) {
	valid := S3Config{
		Endpoint:        "https://s3.us-west-004.backblazeb2.com",
		Region:          "us-west-004",
		Bucket:          testBucket,
		Prefix:          "/tools/",
		AccessKeyID:     "key",
		SecretAccessKey: "secret",
	}

	store, err := NewS3Store(valid)
	if err != nil {
		t.Fatal(err)
	}
	if store.prefix != "tools" {
		t.Fatalf("prefix = %q, want trimmed %q", store.prefix, "tools")
	}

	tests := []struct {
		name   string
		mutate func(*S3Config)
		want   string
	}{
		{name: "missing bucket", mutate: func(c *S3Config) { c.Bucket = " " }, want: "bucket is required"},
		{name: "missing access key", mutate: func(c *S3Config) { c.AccessKeyID = "" }, want: "access key"},
		{name: "missing secret", mutate: func(c *S3Config) { c.SecretAccessKey = "" }, want: "access key"},
		{name: "missing endpoint", mutate: func(c *S3Config) { c.Endpoint = "" }, want: "endpoint must be"},
		{name: "endpoint without scheme", mutate: func(c *S3Config) { c.Endpoint = "s3.example.com" }, want: "endpoint must be"},
		{name: "unsupported scheme", mutate: func(c *S3Config) { c.Endpoint = "ftp://s3.example.com" }, want: "endpoint must be"},
		{name: "traversal prefix", mutate: func(c *S3Config) { c.Prefix = "../escape" }, want: "invalid S3 prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := valid
			tt.mutate(&config)
			if _, err := NewS3Store(config); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("NewS3Store() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestS3StoreWritesObjectUnderPrefixWithDigest(t *testing.T) {
	backend, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, testBucket, "tools")

	content := []byte("select 1;\n")
	artifact, err := store.Write(context.Background(), "postgres/run/dump.sql", func(writer io.Writer) error {
		_, err := writer.Write(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(content)
	if artifact.Key != "postgres/run/dump.sql" || artifact.Size != int64(len(content)) || artifact.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected artifact metadata: %+v", artifact)
	}
	if got := readObject(t, backend, "tools/postgres/run/dump.sql"); !bytes.Equal(got, content) {
		t.Fatalf("stored object = %q, want %q", got, content)
	}
}

func TestS3StoreWritesMultipartObject(t *testing.T) {
	backend, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, testBucket, "")

	content := bytes.Repeat([]byte("0123456789abcdef"), (s3PartSize+1024)/16)
	artifact, err := store.Write(context.Background(), "large.bin", func(writer io.Writer) error {
		_, err := io.Copy(writer, bytes.NewReader(content))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(content)
	if artifact.Size != int64(len(content)) || artifact.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("unexpected artifact metadata: size=%d sha=%s", artifact.Size, artifact.SHA256)
	}
	if got := readObject(t, backend, "large.bin"); !bytes.Equal(got, content) {
		t.Fatalf("stored object length = %d, want %d", len(got), len(content))
	}
}

func TestS3StoreDoesNotCommitObjectWhenProducerFails(t *testing.T) {
	backend, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, testBucket, "tools")

	producerErr := errors.New("pg_dump exited 1")
	_, err := store.Write(context.Background(), "postgres/run/partial.dump", func(writer io.Writer) error {
		if _, err := writer.Write([]byte("partial")); err != nil {
			return err
		}
		return producerErr
	})
	if !errors.Is(err, producerErr) {
		t.Fatalf("Write() error = %v, want producer error", err)
	}
	if _, err := backend.HeadObject(testBucket, "tools/postgres/run/partial.dump"); err == nil {
		t.Fatal("expected no object to be committed after producer failure")
	}
}

func TestS3StoreReportsUploadFailure(t *testing.T) {
	_, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, "missing-bucket", "")

	_, err := store.Write(context.Background(), "postgres/run/dump.sql", func(writer io.Writer) error {
		_, err := writer.Write([]byte("select 1;\n"))
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "upload artifact") {
		t.Fatalf("Write() error = %v, want upload failure", err)
	}
}

func TestS3StoreRejectsInvalidKeysAndCanceledContext(t *testing.T) {
	_, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, testBucket, "")
	noop := func(io.Writer) error { return nil }

	if _, err := store.Write(context.Background(), "../outside", noop); err == nil {
		t.Fatal("expected traversal key to be rejected")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Write(ctx, "postgres/run/dump.sql", noop); !errors.Is(err, context.Canceled) {
		t.Fatalf("Write() error = %v, want context.Canceled", err)
	}
}

func TestPostgresBackupStreamsToS3Store(t *testing.T) {
	backend, endpoint := newFakeS3(t)
	store := newTestS3Store(t, endpoint, testBucket, "tools")

	manifest, err := (PostgresBackup{Store: store, Runner: &fakeCommandRunner{}}).Run(context.Background(), PostgresConfig{
		Databases:      []string{"postgres"},
		IncludeGlobals: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	prefix := "tools/postgres/" + manifest.RunID + "/"
	for _, key := range []string{"globals.sql", "postgres.dump", "manifest.json"} {
		if len(readObject(t, backend, prefix+key)) == 0 {
			t.Fatalf("expected %s to have content", prefix+key)
		}
	}
}
