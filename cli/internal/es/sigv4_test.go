package es

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSignerProducesDeterministicSignature(t *testing.T) {
	signer := Signer{
		AccessKey: "AKIDEXAMPLE",
		SecretKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY",
		Region:    "eu-west-1",
		Service:   "es",
		Now: func() time.Time {
			return time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
		},
	}
	build := func() *http.Request {
		request, err := http.NewRequest("GET", "https://search.example.com/_cluster/health?level=indices&pretty=true", nil)
		if err != nil {
			t.Fatal(err)
		}
		return request
	}
	first := build()
	if err := signer.Sign(first, []byte(`{"query":{"match_all":{}}}`)); err != nil {
		t.Fatal(err)
	}
	second := build()
	if err := signer.Sign(second, []byte(`{"query":{"match_all":{}}}`)); err != nil {
		t.Fatal(err)
	}
	if first.Header.Get("Authorization") != second.Header.Get("Authorization") {
		t.Fatal("signature must be deterministic for the same input")
	}
	authorization := first.Header.Get("Authorization")
	if !strings.HasPrefix(authorization, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261229/eu-west-1/es/aws4_request") {
		t.Fatalf("unexpected authorization header %q", authorization)
	}
	if !strings.Contains(authorization, "SignedHeaders=host;x-amz-content-sha256;x-amz-date") {
		t.Fatalf("unexpected signed headers %q", authorization)
	}
	signature := authorization[strings.LastIndex(authorization, "Signature=")+len("Signature="):]
	if len(signature) != 64 {
		t.Fatalf("unexpected signature length %d", len(signature))
	}
	if first.Header.Get("X-Amz-Date") != "20261229T080000Z" {
		t.Fatalf("unexpected amz date %q", first.Header.Get("X-Amz-Date"))
	}
}

func TestSignerAddsSessionToken(t *testing.T) {
	signer := Signer{
		AccessKey: "AKID", SecretKey: "SECRET", SessionToken: "TOKEN",
		Now: func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
	}
	request, _ := http.NewRequest("GET", "https://example.com/", nil)
	if err := signer.Sign(request, nil); err != nil {
		t.Fatal(err)
	}
	if request.Header.Get("X-Amz-Security-Token") != "TOKEN" {
		t.Fatal("session token header is missing")
	}
	if !strings.Contains(request.Header.Get("Authorization"), "x-amz-security-token") {
		t.Fatal("session token must be included in signed headers")
	}
}

func TestCanonicalQuerySortsKeys(t *testing.T) {
	parsed, err := url.Parse("https://example.com/?b=2&a=1&a=0")
	if err != nil {
		t.Fatal(err)
	}
	if actual := canonicalQuery(parsed); actual != "a=0&a=1&b=2" {
		t.Fatalf("unexpected canonical query %q", actual)
	}
}

func TestCanonicalURI(t *testing.T) {
	parsed, _ := url.Parse("https://example.com/es/_cluster/health")
	if actual := canonicalURI(parsed); actual != "/es/_cluster/health" {
		t.Fatalf("unexpected canonical uri %q", actual)
	}
}

func TestSignerRequiresCredentials(t *testing.T) {
	signer := Signer{}
	request, _ := http.NewRequest("GET", "https://example.com/", nil)
	if err := signer.Sign(request, nil); err == nil {
		t.Fatal("expected an error without credentials")
	}
}
