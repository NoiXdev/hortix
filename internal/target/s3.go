package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// defaultPartSize is the multipart chunk size; it bounds memory use for
// streamed uploads of unknown size.
const defaultPartSize = 64 << 20

// amazonS3Endpoint is used when a target has no endpoint.
const amazonS3Endpoint = "s3.amazonaws.com"

// S3Config configures an S3-compatible target. Insecure means plain HTTP;
// TLS verification is never disabled.
type S3Config struct {
	Name, Endpoint, Region, Bucket, Prefix, AccessKey, SecretKey string
	PathStyle, Insecure                                          bool
}

type s3Target struct {
	name   string
	bucket string
	prefix string // normalised, no leading/trailing slash
	client *minio.Client

	partSize uint64
}

// NewS3 creates an S3 target. No network access happens until first use.
func NewS3(cfg S3Config) (Target, error) {
	if cfg.Bucket == "" {
		return nil, errors.New("s3 target: bucket is required")
	}
	lookup := minio.BucketLookupAuto
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(s3Endpoint(cfg), &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       !cfg.Insecure,
		Region:       cfg.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		// Do not wrap err blindly: keep credentials out of messages.
		return nil, fmt.Errorf("create s3 client for %q: invalid endpoint or options", cfg.Name)
	}
	return &s3Target{
		name:   cfg.Name,
		bucket: cfg.Bucket,
		prefix: strings.Trim(cfg.Prefix, "/"),
		client: client,

		partSize: defaultPartSize,
	}, nil
}

// s3Endpoint is the endpoint the client talks to: the configured one, or
// Amazon S3 when it is empty.
func s3Endpoint(cfg S3Config) string {
	if cfg.Endpoint == "" {
		return amazonS3Endpoint
	}
	return cfg.Endpoint
}

func (t *s3Target) Name() string { return t.name }

func (t *s3Target) full(key string) string {
	key = strings.TrimLeft(key, "/")
	if t.prefix == "" {
		return key
	}
	return t.prefix + "/" + key
}

func (t *s3Target) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	_, err := t.client.PutObject(ctx, t.bucket, t.full(key), r, size, minio.PutObjectOptions{
		PartSize:    t.partSize,
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return fmt.Errorf("put %q to target %q: %w", key, t.name, err)
	}
	return nil
}

func (t *s3Target) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	strip := ""
	if t.prefix != "" {
		strip = t.prefix + "/"
	}
	if prefix != "" && !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	out := []ObjectInfo{}
	for obj := range t.client.ListObjects(ctx, t.bucket, minio.ListObjectsOptions{
		Prefix:    t.full(prefix),
		Recursive: true,
	}) {
		if obj.Err != nil {
			return nil, fmt.Errorf("list %q on target %q: %w", prefix, t.name, obj.Err)
		}
		out = append(out, ObjectInfo{
			Key:     strings.TrimPrefix(obj.Key, strip),
			Size:    obj.Size,
			ModTime: obj.LastModified,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (t *s3Target) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := t.client.GetObject(ctx, t.bucket, t.full(key), minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, err)
	}
	// GetObject is lazy; Stat surfaces missing keys now.
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		if isNotFound(err) {
			return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, ErrNotFound)
		}
		return nil, fmt.Errorf("get %q from target %q: %w", key, t.name, err)
	}
	return obj, nil
}

func (t *s3Target) Delete(ctx context.Context, key string) error {
	err := t.client.RemoveObject(ctx, t.bucket, t.full(key), minio.RemoveObjectOptions{})
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("delete %q from target %q: %w", key, t.name, err)
	}
	return nil
}

func isNotFound(err error) bool {
	// Only a missing key counts; NoSuchBucket (also a 404) is a real error.
	return minio.ToErrorResponse(err).Code == "NoSuchKey"
}
