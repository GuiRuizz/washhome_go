package storage_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/storage"
)

// The S3 case runs against a real server when STORAGE_TEST_S3_ENDPOINT is set,
// for example after `docker compose up -d minio`:
//
//	STORAGE_TEST_S3_ENDPOINT=http://localhost:9000 go test ./internal/storage/
func stores(t *testing.T) map[string]storage.Store {
	out := map[string]storage.Store{"local": storage.NewLocal(t.TempDir())}
	endpoint := os.Getenv("STORAGE_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Log("STORAGE_TEST_S3_ENDPOINT not set: skipping the S3 backend")
		return out
	}
	s3, err := storage.NewS3(context.Background(), storage.S3Options{
		Endpoint:  endpoint,
		AccessKey: envOr("STORAGE_TEST_S3_ACCESS_KEY", "washhome"),
		SecretKey: envOr("STORAGE_TEST_S3_SECRET_KEY", "washhome-dev-secret"),
		Bucket:    envOr("STORAGE_TEST_S3_BUCKET", "washhome-test"),
	})
	if err != nil {
		t.Fatalf("S3: %v", err)
	}
	out["s3"] = s3
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestStoreContract(t *testing.T) {
	ctx := context.Background()
	for name, store := range stores(t) {
		t.Run(name, func(t *testing.T) {
			key := "test/" + uuid.NewString() + "/photo.png"
			body := "fake png bytes"
			if err := store.Put(ctx, key, strings.NewReader(body), int64(len(body)), "image/png"); err != nil {
				t.Fatalf("Put: %v", err)
			}

			obj, err := store.Get(ctx, key)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			got, _ := io.ReadAll(obj.Body)
			obj.Body.Close()
			if string(got) != body || obj.Size != int64(len(body)) || obj.ContentType != "image/png" {
				t.Fatalf("Get = %q, size %d, type %q", got, obj.Size, obj.ContentType)
			}

			if err := store.Delete(ctx, key); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			if _, err := store.Get(ctx, key); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Get after Delete: %v, want ErrNotFound", err)
			}
			if err := store.Delete(ctx, key); err != nil {
				t.Fatalf("Delete of a missing key: %v", err)
			}

			for _, bad := range []string{"", "/abs.png", "a/../b.png", "../escape.png", `a\b.png`, "a//b.png"} {
				if err := store.Put(ctx, bad, strings.NewReader("x"), 1, "image/png"); err == nil {
					t.Errorf("Put(%q) accepted an invalid key", bad)
				}
				if _, err := store.Get(ctx, bad); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("Get(%q) = %v, want ErrNotFound", bad, err)
				}
			}
		})
	}
}
