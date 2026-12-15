// Remove only the disposable bucket created by the verification harness.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func main() {
	bucket := os.Getenv("S3_BUCKET")
	if len(bucket) < 13 || bucket[:12] != "permit-test-" {
		fmt.Fprintln(os.Stderr, "refusing to remove a non-test bucket")
		os.Exit(1)
	}
	client, err := minio.New(os.Getenv("S3_ENDPOINT"), &minio.Options{
		Creds:  credentials.NewStaticV4(os.Getenv("S3_ACCESS_KEY"), os.Getenv("S3_SECRET_KEY"), ""),
		Secure: os.Getenv("S3_USE_SSL") == "true", BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		panic(err)
	}
	ctx := context.Background()
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		panic(err)
	}
	if !exists {
		return
	}
	objects := client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true})
	for result := range client.RemoveObjects(ctx, bucket, objects, minio.RemoveObjectsOptions{}) {
		if result.Err != nil {
			panic(result.Err)
		}
	}
	if err = client.RemoveBucket(ctx, bucket); err != nil {
		panic(err)
	}
}
