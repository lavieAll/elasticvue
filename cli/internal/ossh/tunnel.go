package ossh

import (
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/es"
)

type TunnelOptions struct {
	Target     string
	Identity   string
	Jump       string
	KnownHosts string
	Insecure   bool
	Password   string
	Remote     string
	Local      string
	Timeout    time.Duration
}

type Tunnel struct {
	listener net.Listener
	client   *Client
	once     sync.Once
}

func StartTunnel(opts TunnelOptions) (*Tunnel, string, error) {
	if opts.Remote == "" {
		return nil, "", es.Configf("ssh tunnel requires a remote address host:port")
	}
	client, err := Dial(Options{
		Target:     opts.Target,
		Identity:   opts.Identity,
		Jump:       opts.Jump,
		KnownHosts: opts.KnownHosts,
		Insecure:   opts.Insecure,
		Password:   opts.Password,
		Timeout:    opts.Timeout,
	})
	if err != nil {
		return nil, "", err
	}
	local := opts.Local
	if local == "" {
		local = "127.0.0.1:0"
	}
	listener, err := net.Listen("tcp", local)
	if err != nil {
		client.Close()
		return nil, "", es.Configf("cannot listen on %s for ssh tunnel: %v", local, err)
	}
	tunnel := &Tunnel{listener: listener, client: client}
	go tunnel.accept(opts.Remote)
	return tunnel, listener.Addr().String(), nil
}

func (t *Tunnel) accept(remote string) {
	for {
		conn, err := t.listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			upstream, err := t.client.ssh.Dial("tcp", remote)
			if err != nil {
				return
			}
			defer upstream.Close()
			done := make(chan struct{}, 2)
			go func() {
				io.Copy(upstream, conn)
				done <- struct{}{}
			}()
			go func() {
				io.Copy(conn, upstream)
				done <- struct{}{}
			}()
			<-done
		}()
	}
}

func (t *Tunnel) Close() error {
	var err error
	t.once.Do(func() {
		if t.listener != nil {
			err = t.listener.Close()
		}
		if t.client != nil {
			t.client.Close()
		}
	})
	return err
}

func (t *Tunnel) String() string {
	return fmt.Sprintf("ssh tunnel %s", t.listener.Addr().String())
}
