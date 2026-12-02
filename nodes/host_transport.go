package nodes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodehost"
	"golang.org/x/crypto/ssh"
)

func hostOperation(ctx context.Context, client *ssh.Client, operation string, input any) ([]byte, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return hostStream(ctx, client, operation, bytes.NewReader(body))
}

func hostStream(ctx context.Context, client *ssh.Client, operation string, input io.Reader) ([]byte, error) {
	session, err := openHostSession(ctx, client)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { _ = session.Close() })
	defer stop()
	var output limitedBuffer
	session.Stdin, session.Stdout, session.Stderr = input, &output, io.Discard
	if err := session.Run(nodehost.Prefix + operation); err != nil {
		return nil, errors.New("node_host_operation_failed")
	}
	return output.Bytes(), nil
}

// Every SSH channel invokes the one fixed control selector. No direct-tcpip or
// server-selected target address is permitted by the operational key.
func hostControlDial(client *ssh.Client) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		session, err := openHostSession(ctx, client)
		if err != nil {
			return nil, err
		}
		local, remote := net.Pipe()
		input, err := session.StdinPipe()
		if err != nil {
			session.Close()
			local.Close()
			remote.Close()
			return nil, err
		}
		output, err := session.StdoutPipe()
		if err != nil {
			session.Close()
			local.Close()
			remote.Close()
			return nil, err
		}
		session.Stderr = io.Discard
		stop := context.AfterFunc(ctx, func() { session.Close(); local.Close(); remote.Close() })
		if err := session.Start(nodehost.Prefix + "control"); err != nil {
			stop()
			session.Close()
			local.Close()
			remote.Close()
			return nil, err
		}
		stop()
		go func() { _, _ = io.Copy(input, remote); _ = input.Close() }()
		go func() { _, _ = io.Copy(remote, output); remote.Close(); session.Close() }()
		// Dial cancellation covers channel establishment only. HTTP owns later
		// deadlines through the net.Pipe connection.
		if err := ctx.Err(); err != nil {
			local.Close()
			remote.Close()
			session.Close()
			return nil, err
		}
		return &hostConnection{Conn: local, remote: remote, session: session}, nil
	}
}

// Request cancellation abandons only this channel. A server which never
// answers channel-open is a connection fault and is bounded independently.
func openHostSession(ctx context.Context, client *ssh.Client) (*ssh.Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		session *ssh.Session
		err     error
	}
	results := make(chan result)
	done := make(chan struct{})
	go func() {
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			_ = client.Close()
		}
	}()
	go func() {
		session, err := client.NewSession()
		close(done)
		select {
		case results <- result{session, err}:
		case <-ctx.Done():
			if session != nil {
				session.Close()
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-results:
		return result.session, result.err
	}
}

type hostConnection struct {
	net.Conn
	remote  net.Conn
	session *ssh.Session
}

func (c *hostConnection) Close() error {
	return errors.Join(c.Conn.Close(), c.remote.Close(), c.session.Close())
}

func uploadManagedAgent(ctx context.Context, client *ssh.Client, path, digest string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	header, err := json.Marshal(nodehost.UploadRequest{Digest: digest, Size: stat.Size()})
	if err != nil {
		return err
	}
	return compressedAgentStream(file, func(compressed io.Reader) error {
		_, err := hostStream(ctx, client, "upload", io.MultiReader(bytes.NewReader(append(header, '\n')), compressed))
		return err
	})
}

func verifyHostHelper(ctx context.Context, client *ssh.Client, installation model.NodeInstallation) error {
	body, err := hostOperation(ctx, client, "info", struct{}{})
	if err != nil {
		return err
	}
	var info struct {
		Protocol    int
		ID          uint
		Owner       string
		ControlPort int    `json:"control_port"`
		BootstrapID string `json:"bootstrap_id"`
	}
	if json.Unmarshal(body, &info) != nil || info.Protocol != 1 || info.ID != installation.NodeId || info.Owner != installation.OwnerID || info.ControlPort != installation.ControlPort || info.BootstrapID != installation.BootstrapID {
		return errors.New("node_host_identity_mismatch")
	}
	return nil
}

var errHostAccessRequired = errors.New("node_host_access_required")
