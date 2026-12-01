package objectstore_test

import (
	"testing"

	"github.com/huangxinxinyu/nano-notebook/internal/objectstore"
)

func TestS3StoreRejectsIncompleteOrAmbiguousConfiguration(t *testing.T) {
	tests := []objectstore.S3Config{
		{},
		{Endpoint: "127.0.0.1:9000", AccessKeyID: "key", SecretAccessKey: "secret"},
		{Endpoint: "http://127.0.0.1:9000", AccessKeyID: "key", SecretAccessKey: "secret", Bucket: "replay"},
	}
	for _, config := range tests {
		if _, err := objectstore.NewS3Store(config); err == nil {
			t.Fatalf("NewS3Store(%#v) succeeded", config)
		}
	}
}

func TestS3StoreAcceptsExplicitS3CompatibleConfigurationWithoutConnecting(t *testing.T) {
	store, err := objectstore.NewS3Store(objectstore.S3Config{
		Endpoint: "127.0.0.1:9000", AccessKeyID: "key", SecretAccessKey: "secret",
		Bucket: "nano-agent-replay", Region: "us-east-1",
	})
	if err != nil || store == nil {
		t.Fatalf("NewS3Store = %#v, %v", store, err)
	}
}

func TestS3ConfigRequiresKeysOnlyForStaticCredentials(t *testing.T) {
	tests := []struct {
		name   string
		config objectstore.S3Config
		want   bool
	}{
		{"static by default", objectstore.S3Config{Endpoint: "e", Bucket: "b", AccessKeyID: "k", SecretAccessKey: "s"}, true},
		{"static without keys", objectstore.S3Config{Endpoint: "e", Bucket: "b", Credentials: objectstore.CredentialsStatic}, false},
		{"aws chain without keys", objectstore.S3Config{Endpoint: "e", Bucket: "b", Credentials: objectstore.CredentialsAWS}, true},
		{"aws chain without bucket", objectstore.S3Config{Endpoint: "e", Credentials: objectstore.CredentialsAWS}, false},
		{"unknown source", objectstore.S3Config{Endpoint: "e", Bucket: "b", AccessKeyID: "k", SecretAccessKey: "s", Credentials: "role"}, false},
	}
	for _, test := range tests {
		if got := test.config.Complete(); got != test.want {
			t.Errorf("%s: Complete() = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestS3StoreAcceptsAWSCredentialChainWithoutConnecting(t *testing.T) {
	store, err := objectstore.NewS3Store(objectstore.S3Config{
		Endpoint: "s3.ap-southeast-1.amazonaws.com", Bucket: "nano-sources",
		Region: "ap-southeast-1", UseTLS: true, Credentials: objectstore.CredentialsAWS,
	})
	if err != nil || store == nil {
		t.Fatalf("NewS3Store = %#v, %v", store, err)
	}
}
