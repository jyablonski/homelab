package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// s3PartSize bounds memory: unknown-length uploads buffer one part at a time.
const s3PartSize = 16 << 20

// S3Config configures an S3-compatible artifact store such as Backblaze B2.
type S3Config struct {
	// Endpoint is the service URL, for example https://s3.us-west-004.backblazeb2.com.
	Endpoint        string
	Region          string
	Bucket          string
	Prefix          string
	AccessKeyID     string
	SecretAccessKey string
}

type objectPutter interface {
	PutObject(context.Context, string, string, io.Reader, int64, minio.PutObjectOptions) (minio.UploadInfo, error)
}

// S3Store streams artifacts to an S3-compatible bucket under an optional prefix.
type S3Store struct {
	client objectPutter
	bucket string
	prefix string
}

// NewS3Store creates an S3-compatible artifact store from config.
func NewS3Store(config S3Config) (*S3Store, error) {
	if strings.TrimSpace(config.Bucket) == "" {
		return nil, errors.New("S3 bucket is required")
	}
	if config.AccessKeyID == "" || config.SecretAccessKey == "" {
		return nil, errors.New("S3 access key ID and secret access key are required")
	}

	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") {
		return nil, fmt.Errorf("S3 endpoint must be an http(s) URL, got %q", config.Endpoint)
	}

	prefix := strings.Trim(config.Prefix, "/")
	if prefix != "" {
		if prefix, err = cleanKey(prefix); err != nil {
			return nil, fmt.Errorf("invalid S3 prefix: %w", err)
		}
	}

	client, err := minio.New(endpoint.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(config.AccessKeyID, config.SecretAccessKey, ""),
		Secure: endpoint.Scheme == "https",
		Region: config.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("create S3 client: %w", err)
	}

	return &S3Store{client: client, bucket: config.Bucket, prefix: prefix}, nil
}

// Write streams the artifact to the bucket. If write fails, the reader side
// of the pipe fails too, so the multipart upload is aborted instead of
// committing a truncated object.
func (s *S3Store) Write(ctx context.Context, key string, write func(io.Writer) error) (Artifact, error) {
	relativeKey, err := cleanKey(key)
	if err != nil {
		return Artifact{}, err
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}
	objectKey := path.Join(s.prefix, relativeKey)

	reader, writer := io.Pipe()
	digest := &digestWriter{writer: writer, hash: sha256.New()}
	produced := make(chan error, 1)
	go func() {
		err := write(digest)
		_ = writer.CloseWithError(err)
		produced <- err
	}()

	_, uploadErr := s.client.PutObject(ctx, s.bucket, objectKey, reader, -1, minio.PutObjectOptions{
		ContentType: "application/octet-stream",
		PartSize:    s3PartSize,
	})
	// Unblock the producer if the upload stopped reading early.
	_ = reader.Close()
	writeErr := <-produced

	// A producer failure is the root cause unless it only failed because the
	// upload closed the pipe first.
	if writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
		return Artifact{}, writeErr
	}
	if uploadErr != nil {
		return Artifact{}, fmt.Errorf("upload artifact %q: %w", objectKey, uploadErr)
	}
	if writeErr != nil {
		return Artifact{}, writeErr
	}
	if err := ctx.Err(); err != nil {
		return Artifact{}, err
	}

	return Artifact{
		Key:    relativeKey,
		Size:   digest.size,
		SHA256: hex.EncodeToString(digest.hash.Sum(nil)),
	}, nil
}
