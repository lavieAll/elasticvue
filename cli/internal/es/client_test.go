package es

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testClient(t *testing.T, options Options) *Client {
	t.Helper()
	client, err := New(options)
	if err != nil {
		t.Fatalf("cannot create client: %v", err)
	}
	return client
}

func TestClientSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_cluster/health" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Fatal("user agent must be set")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"green","active_shards":4}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second})
	data, status, err := client.Do(context.Background(), "GET", "_cluster/health", nil, nil, nil)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if status != 200 || !strings.Contains(string(data), "green") {
		t.Fatalf("unexpected response %d %s", status, data)
	}
}

func TestClientAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"type":"security_exception","reason":"unable to authenticate"}}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second})
	_, _, err := client.Do(context.Background(), "GET", "", nil, nil, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if ExitCode(err) != ExitAuth {
		t.Fatalf("expected exit code %d, got %d (%v)", ExitAuth, ExitCode(err), err)
	}
	if !strings.Contains(err.Error(), "unable to authenticate") {
		t.Fatalf("error must include the cluster reason: %v", err)
	}
}

func TestClientNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second})
	_, _, err := client.Do(context.Background(), "GET", "missing", nil, nil, nil)
	if ExitCode(err) != ExitNotFound {
		t.Fatalf("expected not found exit code, got %v", err)
	}
}

func TestClientRetries(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second, MaxRetries: 2})
	_, _, err := client.Do(context.Background(), "GET", "", nil, nil, nil)
	if err != nil {
		t.Fatalf("request should succeed after retries: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestClientTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(80 * time.Millisecond)
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: 15 * time.Millisecond})
	_, _, err := client.Do(context.Background(), "GET", "", nil, nil, nil)
	if err == nil {
		t.Fatal("expected a timeout")
	}
	if ExitCode(err) != ExitNetwork {
		t.Fatalf("expected network exit code, got %d (%v)", ExitCode(err), err)
	}
}

func TestClientSendsBasicAuth(t *testing.T) {
	var user, password string
	var ok bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok = r.BasicAuth()
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second, Auth: Auth{Type: AuthBasic, Username: "elastic", Password: "secret"}})
	if _, _, err := client.Do(context.Background(), "GET", "", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !ok || user != "elastic" || password != "secret" {
		t.Fatalf("basic auth was not sent: %q %q %v", user, password, ok)
	}
}

func TestClientAPIKeyAuth(t *testing.T) {
	var header string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Get("Authorization")
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second, Auth: Auth{Type: AuthAPIKey, APIKey: "id:key"}})
	if _, _, err := client.Do(context.Background(), "GET", "", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(header, "ApiKey ") {
		t.Fatalf("unexpected authorization header %q", header)
	}
}

func TestDecodeJSONPreservesBigIntegers(t *testing.T) {
	body := map[string]any{}
	if err := DecodeJSON([]byte(`{"count":9223372036854775807}`), &body); err != nil {
		t.Fatal(err)
	}
	number, ok := body["count"].(json.Number)
	if !ok || number.String() != "9223372036854775807" {
		t.Fatalf("big integer was corrupted: %#v", body["count"])
	}
}

func TestBuildURLCustomPrefixAndParams(t *testing.T) {
	client := testClient(t, Options{URI: "https://example.com/es/"})
	built, err := client.buildURL("_cluster/health", url.Values{"level": []string{"indices"}})
	if err != nil {
		t.Fatal(err)
	}
	if built != "https://example.com/es/_cluster/health?level=indices" {
		t.Fatalf("unexpected url %q", built)
	}
}

func TestTLSWithCustomCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"green"}`))
	}))
	defer server.Close()
	certPath := filepath.Join(t.TempDir(), "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second, TLS: TLSOptions{CA: certPath}})
	if _, _, err := client.Do(context.Background(), "GET", "_cluster/health", nil, nil, nil); err != nil {
		t.Fatalf("request with custom ca failed: %v", err)
	}
	insecure := testClient(t, Options{URI: server.URL, Timeout: time.Second, TLS: TLSOptions{Insecure: true}})
	if _, _, err := insecure.Do(context.Background(), "GET", "_cluster/health", nil, nil, nil); err != nil {
		t.Fatalf("request with insecure tls failed: %v", err)
	}
	untrusted := testClient(t, Options{URI: server.URL, Timeout: time.Second})
	if _, _, err := untrusted.Do(context.Background(), "GET", "_cluster/health", nil, nil, nil); err == nil {
		t.Fatal("expected tls verification to fail")
	}
}

func TestResponseSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"padding":"` + strings.Repeat("x", 4096) + `"}`))
	}))
	defer server.Close()
	client := testClient(t, Options{URI: server.URL, Timeout: time.Second, MaxResponseBytes: 128})
	_, _, err := client.Do(context.Background(), "GET", "_cluster/health", nil, nil, nil)
	if err == nil {
		t.Fatal("expected a response size error")
	}
	if ExitCode(err) != ExitInternal {
		t.Fatalf("unexpected exit code %d", ExitCode(err))
	}
	if !strings.Contains(MessageOf(err), "response") {
		t.Fatalf("error must mention the response limit: %v", err)
	}
}

func TestExitCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		code int
	}{
		{Usagef("bad"), ExitUsage},
		{Configf("bad"), ExitConfig},
		{Authf("bad"), ExitAuth},
		{NotFoundf("bad"), ExitNotFound},
		{Unsupportedf("bad", ""), ExitUnsupported},
		{Partialf("bad"), ExitPartial},
		{NeedConfirmf("bad"), ExitNeedConfirm},
		{Internalf(nil, "bad"), ExitInternal},
	}
	for _, entry := range cases {
		if actual := ExitCode(entry.err); actual != entry.code {
			t.Fatalf("unexpected exit code for %v: %d", entry.err, actual)
		}
	}
}
