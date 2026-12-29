package ossh

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Options struct {
	Target     string
	Identity   string
	Jump       string
	KnownHosts string
	Insecure   bool
	Password   string
	Timeout    time.Duration
}

type target struct {
	User string
	Host string
	Port string
}

func parseTarget(raw string) (target, error) {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "ssh://")
	if value == "" {
		return target{}, es.Usagef("ssh target is empty, expected user@host[:port]")
	}
	result := target{Port: "22"}
	if at := strings.LastIndex(value, "@"); at >= 0 {
		result.User = value[:at]
		value = value[at+1:]
	}
	if result.User == "" {
		if current, err := user.Current(); err == nil {
			result.User = current.Username
		} else {
			result.User = "root"
		}
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		result.Host = host
		result.Port = port
	} else {
		result.Host = value
	}
	if result.Host == "" {
		return target{}, es.Usagef("ssh target %q has no host", raw)
	}
	return result, nil
}

func (t target) address() string {
	return net.JoinHostPort(t.Host, t.Port)
}

func (t target) label() string {
	return t.User + "@" + t.address()
}

type Client struct {
	ssh    *ssh.Client
	target target
	jump   *ssh.Client
}

func Dial(opts Options) (*Client, error) {
	parsed, err := parseTarget(opts.Target)
	if err != nil {
		return nil, err
	}
	authMethods, agentConn, err := authMethods(opts)
	if err != nil {
		return nil, err
	}
	if agentConn != nil {
		defer agentConn.Close()
	}
	hostKeyCallback, err := hostKeyCallback(opts)
	if err != nil {
		return nil, err
	}
	config := &ssh.ClientConfig{
		User:            parsed.User,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         timeoutOr(opts.Timeout, 15*time.Second),
	}
	client, err := dial(config, parsed.address(), opts)
	if err != nil {
		return nil, err
	}
	return &Client{ssh: client, target: parsed}, nil
}

func dial(config *ssh.ClientConfig, address string, opts Options) (*ssh.Client, error) {
	if strings.TrimSpace(opts.Jump) == "" {
		client, err := ssh.Dial("tcp", address, config)
		if err != nil {
			return nil, describeDialError(err, address)
		}
		return client, nil
	}
	jumpTarget, err := parseTarget(opts.Jump)
	if err != nil {
		return nil, err
	}
	jumpClient, err := ssh.Dial("tcp", jumpTarget.address(), config)
	if err != nil {
		return nil, describeDialError(err, jumpTarget.address())
	}
	conn, err := jumpClient.Dial("tcp", address)
	if err != nil {
		jumpClient.Close()
		return nil, es.Networkf(err, fmt.Sprintf("jump host cannot reach %s", address))
	}
	clientConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		conn.Close()
		jumpClient.Close()
		return nil, describeDialError(err, address)
	}
	return ssh.NewClient(clientConn, channels, requests), nil
}

func (c *Client) Target() string {
	return c.target.label()
}

func (c *Client) Close() error {
	if c.ssh != nil {
		return c.ssh.Close()
	}
	return nil
}

func (c *Client) Run(ctx context.Context, script string) ([]byte, error) {
	session, err := c.ssh.NewSession()
	if err != nil {
		return nil, es.Networkf(err, "cannot open ssh session")
	}
	defer session.Close()
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	session.Stdin = strings.NewReader(script)
	go func() {
		data, runErr := session.Output("sh -s")
		done <- result{data: data, err: runErr}
	}()
	select {
	case <-ctx.Done():
		session.Signal(ssh.SIGKILL)
		return nil, es.Networkf(ctx.Err(), "ssh command cancelled")
	case outcome := <-done:
		if outcome.err != nil {
			return nil, es.Networkf(outcome.err, fmt.Sprintf("ssh command failed on %s: %v", c.target.label(), outcome.err))
		}
		return outcome.data, nil
	}
}

func authMethods(opts Options) ([]ssh.AuthMethod, net.Conn, error) {
	methods := []ssh.AuthMethod{}
	var agentConn net.Conn
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket != "" {
		conn, err := net.Dial("unix", socket)
		if err == nil {
			agentConn = conn
			methods = append(methods, ssh.PublicKeysCallback(agent.NewClient(conn).Signers))
		}
	}
	identity := opts.Identity
	if identity == "" {
		identity = defaultIdentity()
	}
	if identity != "" {
		data, err := os.ReadFile(identity)
		if err != nil {
			if agentConn == nil {
				if agentConn != nil {
					agentConn.Close()
				}
				return nil, nil, es.Configf("cannot read ssh identity %q: %v", identity, err)
			}
		} else {
			signer, signErr := ssh.ParsePrivateKey(data)
			if signErr != nil {
				if _, passphraseErr := ssh.ParsePrivateKeyWithPassphrase(data, []byte(opts.Password)); passphraseErr == nil {
					signer, signErr = ssh.ParsePrivateKeyWithPassphrase(data, []byte(opts.Password))
				}
			}
			if signErr != nil {
				if agentConn == nil {
					return nil, nil, es.Configf("cannot parse ssh identity %q: %v", identity, signErr)
				}
			} else {
				methods = append(methods, ssh.PublicKeys(signer))
			}
		}
	}
	if opts.Password != "" {
		methods = append(methods, ssh.Password(opts.Password))
	}
	if len(methods) == 0 {
		return nil, nil, es.Configf("no ssh authentication method available, provide --identity or start ssh-agent")
	}
	return methods, agentConn, nil
}

func defaultIdentity() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates := []string{"id_ed25519", "id_rsa", "id_ecdsa"}
	for _, name := range candidates {
		path := filepath.Join(home, ".ssh", name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func hostKeyCallback(opts Options) (ssh.HostKeyCallback, error) {
	if opts.Insecure {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	path := opts.KnownHosts
	if path == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, ".ssh", "known_hosts")
		}
	}
	if path == "" {
		return nil, es.Configf("cannot determine known_hosts path, use --ssh-insecure to skip host key verification")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, es.Configf("known_hosts %q is not readable, add the host key with ssh-keyscan or use --ssh-insecure", path)
	}
	callback, err := knownhosts.New(path)
	if err != nil {
		return nil, es.Configf("cannot parse known_hosts %q: %v", path, err)
	}
	return callback, nil
}

func describeDialError(err error, address string) error {
	message := err.Error()
	host := address
	if parsedHost, _, splitErr := net.SplitHostPort(address); splitErr == nil {
		host = parsedHost
	}
	switch {
	case strings.Contains(message, "unable to authenticate") || strings.Contains(message, "no supported methods remain"):
		return es.Authf(fmt.Sprintf("ssh authentication to %s failed", address))
	case strings.Contains(message, "connection refused"):
		return es.Networkf(err, fmt.Sprintf("ssh connection to %s refused", address))
	case strings.Contains(message, "i/o timeout"):
		return es.Networkf(err, fmt.Sprintf("ssh connection to %s timed out", address))
	case strings.Contains(message, "knownhosts") || strings.Contains(message, "key is unknown"):
		return es.NewError(es.ExitConfig, "ssh_host_key", fmt.Sprintf("host key verification failed for %s", host),
			"add the host key with ssh-keyscan or use --ssh-insecure")
	default:
		return es.Networkf(err, fmt.Sprintf("cannot connect to %s: %v", address, err))
	}
}

func timeoutOr(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

func parseIntOr(value string, fallback int) int {
	number, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return number
}
