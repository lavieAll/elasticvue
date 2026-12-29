package es

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const DefaultUserAgent = "esctl"

type TLSOptions struct {
	CA         string
	ClientCert string
	ClientKey  string
	Insecure   bool
	MinVersion string
	ServerName string
}

type Options struct {
	URI              string
	Auth             Auth
	TLS              TLSOptions
	Proxy            string
	Timeout          time.Duration
	MaxRetries       int
	MaxResponseBytes int64
	Verbose          bool
	LogWriter        io.Writer
	UserAgent        string
}

type Client struct {
	base             *url.URL
	http             *http.Client
	auth             Auth
	timeout          time.Duration
	maxRetries       int
	maxResponseBytes int64
	verbose          bool
	logWriter        io.Writer
	userAgent        string
}

func New(opts Options) (*Client, error) {
	base, err := url.Parse(strings.TrimSpace(opts.URI))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, Configf("invalid cluster uri %q, expected http(s)://host:port", opts.URI)
	}
	tlsConfig, err := buildTLSConfig(opts.TLS)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		TLSClientConfig:     tlsConfig,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
		DisableCompression:  false,
		ForceAttemptHTTP2:   true,
	}
	if opts.Proxy != "" {
		proxyURL, parseErr := url.Parse(opts.Proxy)
		if parseErr != nil {
			return nil, Configf("invalid proxy url %q", opts.Proxy)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	} else {
		transport.Proxy = http.ProxyFromEnvironment
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxResponse := opts.MaxResponseBytes
	if maxResponse <= 0 {
		maxResponse = 512 * 1024 * 1024
	}
	logWriter := opts.LogWriter
	if logWriter == nil {
		logWriter = os.Stderr
	}
	userAgent := opts.UserAgent
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}
	return &Client{
		base:             base,
		http:             &http.Client{Transport: transport},
		auth:             opts.Auth,
		timeout:          timeout,
		maxRetries:       opts.MaxRetries,
		maxResponseBytes: maxResponse,
		verbose:          opts.Verbose,
		logWriter:        logWriter,
		userAgent:        userAgent,
	}, nil
}

func buildTLSConfig(opts TLSOptions) (*tls.Config, error) {
	config := &tls.Config{InsecureSkipVerify: opts.Insecure}
	if opts.ServerName != "" {
		config.ServerName = opts.ServerName
	}
	switch opts.MinVersion {
	case "", "1.2":
		config.MinVersion = tls.VersionTLS12
	case "1.3":
		config.MinVersion = tls.VersionTLS13
	case "1.1":
		config.MinVersion = tls.VersionTLS11
	default:
		return nil, Configf("invalid tls min version %q, expected 1.1, 1.2 or 1.3", opts.MinVersion)
	}
	if opts.CA != "" {
		pem, err := os.ReadFile(opts.CA)
		if err != nil {
			return nil, Configf("cannot read ca certificate %q: %v", opts.CA, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, Configf("ca certificate %q contains no valid certificates", opts.CA)
		}
		config.RootCAs = pool
	}
	if opts.ClientCert != "" || opts.ClientKey != "" {
		if opts.ClientCert == "" || opts.ClientKey == "" {
			return nil, Configf("client certificate and client key must be provided together")
		}
		cert, err := tls.LoadX509KeyPair(opts.ClientCert, opts.ClientKey)
		if err != nil {
			return nil, Configf("cannot load client certificate: %v", err)
		}
		config.Certificates = []tls.Certificate{cert}
	}
	return config, nil
}

func (c *Client) URI() string {
	return strings.TrimSuffix(c.base.String(), "/")
}

func (c *Client) Timeout() time.Duration {
	return c.timeout
}

func (c *Client) Do(ctx context.Context, method, path string, params url.Values, body []byte, header http.Header) ([]byte, int, error) {
	attempts := c.maxRetries + 1
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		data, status, retryable, err := c.doOnce(ctx, method, path, params, body, header)
		if err == nil {
			return data, status, nil
		}
		lastErr = err
		if !retryable || attempt == attempts-1 {
			break
		}
		delay := backoff(attempt)
		select {
		case <-ctx.Done():
			return nil, 0, Networkf(ctx.Err(), "request cancelled")
		case <-time.After(delay):
		}
	}
	return nil, 0, lastErr
}

func (c *Client) doOnce(ctx context.Context, method, path string, params url.Values, body []byte, header http.Header) ([]byte, int, bool, error) {
	requestURL, err := c.buildURL(path, params)
	if err != nil {
		return nil, 0, false, Usagef("invalid request path %q", path)
	}
	requestCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(requestCtx, method, requestURL, reader)
	if err != nil {
		return nil, 0, false, Usagef("cannot build request: %v", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, values := range header {
		for _, value := range values {
			req.Header.Set(key, value)
		}
	}
	if err := c.auth.Apply(req, body); err != nil {
		return nil, 0, false, err
	}

	if c.verbose {
		fmt.Fprintf(c.logWriter, "> %s %s\n", method, redactURL(requestURL))
	}
	response, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return nil, 0, true, Networkf(err, fmt.Sprintf("request timed out after %s", c.timeout))
		}
		return nil, 0, true, Networkf(err, describeNetworkError(err, c.base.Host))
	}
	defer response.Body.Close()

	data, readErr := ReadLimited(response.Body, c.maxResponseBytes)
	if readErr != nil {
		if coded, ok := readErr.(*Error); ok {
			return nil, response.StatusCode, false, coded
		}
		return nil, response.StatusCode, true, Networkf(readErr, "failed to read response body")
	}
	if c.verbose {
		fmt.Fprintf(c.logWriter, "< %d %s\n", response.StatusCode, http.StatusText(response.StatusCode))
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return data, response.StatusCode, false, nil
	}
	apiErr := FromResponse(response.StatusCode, method, path, data)
	retryable := response.StatusCode == 429 || response.StatusCode == 502 || response.StatusCode == 503 || response.StatusCode == 504
	if retryable {
		if after := response.Header.Get("Retry-After"); after != "" {
			if seconds, convErr := strconv.Atoi(after); convErr == nil && seconds > 0 && seconds <= 30 {
				select {
				case <-ctx.Done():
				case <-time.After(time.Duration(seconds) * time.Second):
				}
			}
		}
	}
	return nil, response.StatusCode, retryable, apiErr
}

func (c *Client) buildURL(path string, params url.Values) (string, error) {
	cleanPath := strings.TrimPrefix(strings.TrimSpace(path), "/")
	basePath := strings.TrimSuffix(c.base.Path, "/")
	full := *c.base
	full.Path = basePath + "/" + cleanPath
	if cleanPath == "" {
		full.Path = basePath + "/"
	}
	full.RawQuery = params.Encode()
	return full.String(), nil
}

func describeNetworkError(err error, host string) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Sprintf("cannot resolve host %q", dnsErr.Name)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "connection timed out"
	}
	message := err.Error()
	if strings.Contains(message, "connection refused") {
		return fmt.Sprintf("connection refused by %s", host)
	}
	if strings.Contains(message, "certificate") || strings.Contains(message, "tls") {
		return fmt.Sprintf("tls handshake failed: %s", message)
	}
	return fmt.Sprintf("cannot reach %s: %s", host, message)
}

func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if parsed.User != nil {
		parsed.User = url.UserPassword(parsed.User.Username(), "redacted")
	}
	return parsed.String()
}

func backoff(attempt int) time.Duration {
	base := 150 * time.Millisecond
	delay := base << attempt
	if delay > 4*time.Second {
		delay = 4 * time.Second
	}
	jitter := time.Duration(rand.Int63n(int64(base)))
	return delay + jitter
}

func DecodeJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return Internalf(err, "cannot parse cluster response as json")
	}
	return nil
}

func DecodeAny(data []byte) (any, error) {
	var value any
	if err := DecodeJSON(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func DecodeObject(data []byte) (map[string]any, error) {
	var value map[string]any
	if err := DecodeJSON(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}
