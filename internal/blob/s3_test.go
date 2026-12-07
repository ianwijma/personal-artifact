//go:build s3it

package blob

import (
	"context"
	"os"
	"testing"
)

// Run with: go test -tags s3it ./internal/blob/ with PA_TEST_S3_URL set, e.g.
// s3://bucket?endpoint=http://localhost:3900&region=garage&use_path_style=true
// plus AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY.
func TestS3(t *testing.T) {
	u := os.Getenv("PA_TEST_S3_URL")
	if u == "" {
		t.Skip("PA_TEST_S3_URL not set")
	}
	s, err := Open(context.Background(), u)
	if err != nil {
		t.Fatal(err)
	}
	testStore(t, s)
}
